package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ============================================================
// 配置文件：与 exe 同级的 config.json
// 用于控制百度地图 / 高德地图接口的开关、密钥，以及天气功能开关。
// 密钥只在服务端使用，不会下发给前端。
// ============================================================

// ProviderConfig 单个地图服务配置
type ProviderConfig struct {
	Enabled bool   `json:"enabled"` // 是否启用
	Key     string `json:"key"`     // 高德：Web 服务 Key
	AK      string `json:"ak"`      // 百度：AK
	SK      string `json:"sk"`      // 百度：SK（SN 校验，可选）
	Secret  string `json:"secret"`  // 高德：安全密钥（JS API 用，可选）
}

// StorageConfig 相册存储配置
type StorageConfig struct {
	Mode string `json:"mode"` // client | server
}

// AppConfig 完整配置
type AppConfig struct {
	Maps struct {
		Provider string         `json:"provider"` // 首选服务商：amap | baidu
		Amap     ProviderConfig `json:"amap"`
		Baidu    ProviderConfig `json:"baidu"`
	} `json:"maps"`
	Weather struct {
		Enabled  bool   `json:"enabled"`  // 是否启用天气
		Provider string `json:"provider"` // amap | baidu | auto（auto = 跟随 maps.provider）
	} `json:"weather"`
	Storage StorageConfig `json:"storage"` // 相册照片存储位置
}

var (
	cfg     AppConfig
	cfgPath string
	cfgMu   sync.RWMutex
)

// configTemplate 首次启动时写入的默认配置模板
func configTemplate() string {
	return `{
  // 地图服务配置：enabled 控制是否启用，key/ak 填自己申请的密钥
  // 高德：https://console.amap.com 申请「Web服务」类型 Key
  // 百度：https://lbsyun.baidu.com/apiconsole 申请「服务端」类型 AK
  "maps": {
    // provider: 首选服务商 amap（高德）或 baidu（百度）；首选不可用时自动切换到另一个已启用的
    "provider": "amap",
    "amap": {
      "enabled": false,
      "key": "",
      "secret": ""
    },
    "baidu": {
      "enabled": false,
      "ak": "",
      "sk": ""
    }
  },
  // 天气功能（基于地图服务商的天气接口，需对应服务商已启用）
  "weather": {
    "enabled": true,
    "provider": "auto"
  },
  // 相册照片存哪里：
  //   client —— 只存在浏览器本地（IndexedDB），服务端不保存照片本体，只登记元数据用于验真
  //   server —— 照片上传到服务端保存（assets/photos），多设备可共用相册
  "storage": {
    "mode": "client"
  }
}
`
}

// loadConfig 读取与 exe 同级的 config.json，不存在则生成模板
func loadConfig() error {
	dir := exeDir()
	cfgPath = filepath.Join(dir, "config.json")

	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		if err := os.WriteFile(cfgPath, []byte(configTemplate()), 0644); err != nil {
			log.Printf("⚠ 无法写入配置模板 %s: %v", cfgPath, err)
		} else {
			log.Printf("已生成配置文件模板: %s（填写地图密钥后重启生效）", cfgPath)
		}
		cfg = defaultConfig()
		return nil
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		cfg = defaultConfig()
		return err
	}
	// 允许带注释（// 与 /* */），做一次简单剥离
	clean := stripJSONComments(string(data))
	var c AppConfig
	if err := json.Unmarshal([]byte(clean), &c); err != nil {
		log.Printf("⚠ 配置文件解析失败（%v），将使用默认配置", err)
		cfg = defaultConfig()
		return err
	}
	// 相册存储模式容错：空值或非法值统一回落为 client
	c.Storage.Mode = normalizeStorageMode(c.Storage.Mode)
	cfgMu.Lock()
	cfg = c
	cfgMu.Unlock()
	return nil
}

// normalizeStorageMode 归一化相册存储模式：只有 "server" 才是服务端存储
func normalizeStorageMode(mode string) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "server" || m == "server-only" || m == "remote" {
		return "server"
	}
	return "client"
}

// storageMode 当前相册照片存储位置：server = 服务端，client = 浏览器本地
func storageMode() string {
	return normalizeStorageMode(snapshotConfig().Storage.Mode)
}

// serverStorage 照片是否保存在服务端
func serverStorage() bool {
	return storageMode() == "server"
}

func defaultConfig() AppConfig {
	var c AppConfig
	c.Maps.Provider = "amap"
	c.Weather.Enabled = true
	c.Weather.Provider = "auto"
	c.Storage.Mode = "client"
	return c
}

// exeDir 返回可执行文件所在目录
func exeDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	wd, _ := os.Getwd()
	return wd
}

// stripJSONComments 去掉 // 与 /* */ 注释（不处理字符串内的内容）
func stripJSONComments(s string) string {
	var b strings.Builder
	var inStr, inLine, inBlock bool
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inLine:
			if c == '\n' {
				inLine = false
				b.WriteByte(c)
			}
		case inBlock:
			if c == '*' && i+1 < len(s) && s[i+1] == '/' {
				inBlock = false
				i++
			}
		case inStr:
			if c == '\\' && i+1 < len(s) {
				b.WriteByte(c)
				i++
				b.WriteByte(s[i])
				continue
			}
			if c == '"' {
				inStr = false
			}
			b.WriteByte(c)
		default:
			switch {
			case c == '"':
				inStr = true
				b.WriteByte(c)
			case c == '/' && i+1 < len(s) && s[i+1] == '/':
				inLine = true
				i++
			case c == '/' && i+1 < len(s) && s[i+1] == '*':
				inBlock = true
				i++
			default:
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// ============ 配置读取辅助 ============

func snapshotConfig() AppConfig {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg
}

// providerReady 判断某服务商是否已启用且密钥已配置
func providerReady(name string) bool {
	c := snapshotConfig()
	switch name {
	case "amap":
		return c.Maps.Amap.Enabled && strings.TrimSpace(c.Maps.Amap.Key) != ""
	case "baidu":
		return c.Maps.Baidu.Enabled && strings.TrimSpace(c.Maps.Baidu.AK) != ""
	}
	return false
}

// pickProvider 选择可用的服务商：优先 preferred，其次配置的首选，再其次另一个
func pickProvider(preferred string) string {
	c := snapshotConfig()
	candidates := []string{}
	if preferred != "" && preferred != "auto" {
		candidates = append(candidates, preferred)
	}
	if p := strings.ToLower(strings.TrimSpace(c.Maps.Provider)); p != "" {
		candidates = append(candidates, p)
	}
	candidates = append(candidates, "amap", "baidu")
	for _, name := range candidates {
		if providerReady(name) {
			return name
		}
	}
	return ""
}

// anotherProvider 返回另一个可用服务商（用于失败自动切换）
func anotherProvider(failed string) string {
	for _, name := range []string{"amap", "baidu"} {
		if name != failed && providerReady(name) {
			return name
		}
	}
	return ""
}

// mapServiceEnabled 是否启用了任一地图服务
func mapServiceEnabled() bool {
	return providerReady("amap") || providerReady("baidu")
}

func weatherEnabled() bool {
	return snapshotConfig().Weather.Enabled && mapServiceEnabled()
}

// weatherProvider 天气使用的服务商
func weatherProvider() string {
	c := snapshotConfig()
	p := strings.ToLower(strings.TrimSpace(c.Weather.Provider))
	if p == "" || p == "auto" {
		return pickProvider("")
	}
	return pickProvider(p)
}

// publicConfig 下发给前端的配置（不含任何密钥）
func publicConfig() map[string]any {
	return map[string]any{
		"maps": map[string]any{
			"enabled":  mapServiceEnabled(),
			"provider": mapProviderName(pickProvider("")),
			"amap":     map[string]any{"enabled": providerReady("amap")},
			"baidu":    map[string]any{"enabled": providerReady("baidu")},
		},
		"weather": map[string]any{
			"enabled":  weatherEnabled(),
			"provider": mapProviderName(weatherProvider()),
		},
		"storage": map[string]any{
			"mode":     storageMode(),
			"server":   serverStorage(),
			"readable": storageModeCN(),
		},
	}
}

// storageModeCN 存储模式的中文说明
func storageModeCN() string {
	if serverStorage() {
		return "服务端相册"
	}
	return "本地相册"
}

// logConfigStatus 启动时打印配置状态
func logConfigStatus() {
	log.Printf("  配置文件:    %s", cfgPath)
	if serverStorage() {
		log.Printf("  相册存储:    服务端（%s），可从任意设备访问同一相册", photoDir)
	} else {
		log.Printf("  相册存储:    浏览器本地（IndexedDB），服务端只登记元数据")
	}
	if !mapServiceEnabled() {
		log.Printf("  地图服务:    未启用（在 config.json 中填写密钥并设 enabled=true 后重启）")
		return
	}
	var names []string
	if providerReady("amap") {
		names = append(names, "高德")
	}
	if providerReady("baidu") {
		names = append(names, "百度")
	}
	log.Printf("  地图服务:    %s（首选 %s）", strings.Join(names, " + "), mapProviderName(pickProvider("")))
	log.Printf("  天气功能:    %s", boolCN(weatherEnabled()))

	// 后台自检：联网探测密钥是否真的可用，结果打印到日志
	go func() {
		for _, d := range selfTestMaps(0, 0) {
			if !d.Enabled {
				continue
			}
			if d.GeoOK {
				log.Printf("  [地图自检] %s：地址解析正常 → %s", d.Name, d.Address)
				if weatherEnabled() {
					if d.Weather {
						log.Printf("  [地图自检] %s：天气正常 → %s", d.Name, d.WMsg)
					} else {
						log.Printf("  [地图自检] %s：天气查询失败 → %s", d.Name, d.WMsg)
					}
				}
			} else {
				log.Printf("  [地图自检] %s：地址解析失败 → %s", d.Name, d.GeoMsg)
				log.Printf("  [地图自检] %s：修复建议 → %s", d.Name, d.Hint)
			}
		}
		log.Printf("  [地图自检] 也可访问 https://localhost:%d/api/maps/selftest 查看完整诊断", httpsPort)
	}()
}

func mapProviderName(p string) string {
	switch p {
	case "amap":
		return "高德"
	case "baidu":
		return "百度"
	}
	return "无"
}

func boolCN(b bool) string {
	if b {
		return "启用"
	}
	return "关闭"
}
