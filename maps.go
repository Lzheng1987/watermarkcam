package main

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// ============================================================
// 地图服务：百度 / 高德
//   · 逆地理编码（坐标 → 地址名称）
//   · 天气查询（实况）
// 密钥只在服务端使用，前端通过 /api/geo/reverse 与 /api/weather 间接调用
// ============================================================

// GeoInfo 逆地理编码结果
type GeoInfo struct {
	Provider  string `json:"provider"`
	Formatted string `json:"address"` // 完整地址名称
	Province  string `json:"province"`
	City      string `json:"city"`
	District  string `json:"district"`
	Township  string `json:"township"`
	Adcode    string `json:"adcode"`
	POI       string `json:"poi"`
}

// WeatherInfo 天气实况
type WeatherInfo struct {
	Provider    string `json:"provider"`
	Province    string `json:"province"`
	City        string `json:"city"`
	District    string `json:"district"`
	Adcode      string `json:"adcode"`
	Weather     string `json:"weather"`
	Temperature string `json:"temperature"`
	WindDir     string `json:"windDir"`
	WindPower   string `json:"windPower"`
	Humidity    string `json:"humidity"`
	ReportTime  string `json:"reportTime"`
}

var mapClient = &http.Client{Timeout: 8 * time.Second}

// ---------- 简单缓存（10 分钟，按坐标 4 位小数即 ~11m 精度） ----------
var (
	cacheMu    sync.RWMutex
	geoCache   = map[string]cacheItem{}
	weatherCch = map[string]cacheItem{}
)

type cacheItem struct {
	v     any
	expAt time.Time
}

func cacheGet(m map[string]cacheItem, k string) (any, bool) {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	it, ok := m[k]
	if !ok || time.Now().After(it.expAt) {
		return nil, false
	}
	return it.v, true
}

func cacheSet(m map[string]cacheItem, k string, v any, ttl time.Duration) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	m[k] = cacheItem{v: v, expAt: time.Now().Add(ttl)}
	// 防止无限增长
	if len(m) > 500 {
		for key, it := range m {
			if time.Now().After(it.expAt) {
				delete(m, key)
			}
		}
	}
}

func cacheKey(lat, lng float64) string {
	return fmt.Sprintf("%.4f,%.4f", lat, lng)
}

// ---------- HTTP 辅助 ----------

func httpGetJSON(rawURL string) (map[string]any, error) {
	resp, err := mapClient.Get(rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("响应解析失败: %v", err)
	}
	return out, nil
}

// ================= 数字签名 =================

// amapSign 高德 Web 服务数字签名（配置了 secret 时才需要）
// 规则：除 sig 外的请求参数按参数名升序拼接 k=v&k=v，末尾拼 secret，取 md5 小写
func amapSign(params map[string]string, secret string) string {
	if strings.TrimSpace(secret) == "" {
		return ""
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "sig" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(params[k])
		b.WriteString("&")
	}
	b.WriteString(secret)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// amapURL 构造高德请求 URL；withSig=true 时附带数字签名
func amapURL(path string, params map[string]string, withSig bool) string {
	c := snapshotConfig()
	vals := url.Values{}
	raw := url.Values{}
	for k, v := range params {
		vals.Set(k, v)
		raw.Set(k, v) // 签名用的是未编码原值
	}
	vals.Set("key", strings.TrimSpace(c.Maps.Amap.Key))
	raw.Set("key", strings.TrimSpace(c.Maps.Amap.Key))
	if withSig {
		if sig := amapSign(mapToStr(raw), strings.TrimSpace(c.Maps.Amap.Secret)); sig != "" {
			vals.Set("sig", sig)
		}
	}
	return "https://restapi.amap.com" + path + "?" + vals.Encode()
}

// amapGet 请求高德接口：先不带签名，若接口要求数字签名则自动带 sig 重试
func amapGet(path string, params map[string]string) (map[string]any, error) {
	data, err := httpGetJSON(amapURL(path, params, false))
	if err != nil {
		return nil, err
	}
	if strOf(data["infocode"]) == "10007" && strings.TrimSpace(snapshotConfig().Maps.Amap.Secret) != "" {
		if d2, err2 := httpGetJSON(amapURL(path, params, true)); err2 == nil {
			return d2, nil
		}
	}
	return data, nil
}

func mapToStr(v url.Values) map[string]string {
	out := make(map[string]string, len(v))
	for k, vv := range v {
		out[k] = vv[0]
	}
	return out
}

// baiduSN 百度 SN 校验签名
// 官方算法：sn = md5( URLEncoder.encode(path?query + sk, "UTF-8") )
// 关键：必须先把「已编码的 path?query」与 sk 拼接后的**整体**再做一次 URL 编码，然后取 md5。
// 漏掉这层编码会直接导致 211（APP SN 校验失败）。
func baiduSN(rawQuery string, sk string) string {
	if strings.TrimSpace(sk) == "" {
		return ""
	}
	sum := md5.Sum([]byte(url.QueryEscape(rawQuery + sk)))
	return hex.EncodeToString(sum[:])
}

// baiduURL 构造百度请求 URL；withSN=true 时附带 sn 签名
func baiduURL(path string, params map[string]string, withSN bool) string {
	c := snapshotConfig()
	params["ak"] = strings.TrimSpace(c.Maps.Baidu.AK)
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	raw := path + "?" + q.Encode()
	if withSN {
		if sn := baiduSN(raw, strings.TrimSpace(c.Maps.Baidu.SK)); sn != "" {
			raw += "&sn=" + sn
		}
	}
	return "https://api.map.baidu.com" + raw
}

// baiduGet 请求百度接口：先不带 sn，若接口要求 SN 校验（211）则自动补 sn 重试
// 说明：211 = APP SN 校验失败，表示该 AK 在控制台选择的校验方式是「SN 校验」，必须带签名。
//
//	（102 是 MCODE 参数不存在，不是 SN 失败，这里一并兼容）
func baiduGet(path string, params map[string]string) (map[string]any, error) {
	params["ak"] = strings.TrimSpace(snapshotConfig().Maps.Baidu.AK)
	hasSK := strings.TrimSpace(snapshotConfig().Maps.Baidu.SK) != ""
	// 已配置 sk 时先带签名请求（SN 校验型 AK 一次就过）
	if hasSK {
		if d, err := httpGetJSON(baiduURL(path, params, true)); err == nil {
			st := strOf(d["status"])
			// 仅鉴权类错误（211 SN 失败 / 210 IP 失败）才继续尝试不带签名的请求
			if st == "0" || (st != "211" && st != "210") {
				return d, nil
			}
		}
	}
	data, err := httpGetJSON(baiduURL(path, params, false))
	if err != nil {
		return nil, err
	}
	st := strOf(data["status"])
	if (st == "211" || st == "102") && hasSK {
		if d2, err2 := httpGetJSON(baiduURL(path, params, true)); err2 == nil {
			return d2, nil
		}
	}
	return data, nil
}

// ================= 错误诊断 =================

// amapErrMsg 把高德返回的 info/infocode 翻译为可操作的中文提示
func amapErrMsg(info, infocode string) string {
	if known, ok := amapInfocodeCN[infocode]; ok {
		return fmt.Sprintf("%s（%s / %s）", known, info, infocode)
	}
	if info != "" {
		return fmt.Sprintf("%s（info=%s）", info, infocode)
	}
	return fmt.Sprintf("高德接口返回异常（infocode=%s）", infocode)
}

var amapInfocodeCN = map[string]string{
	"10000": "请求正常",
	"10001": "高德 Key 不正确或已过期，请到控制台核对「Web服务」类型的 Key",
	"10002": "没有权限使用该服务，请检查该 Key 是否开通了「逆地理编码 / 天气」服务",
	"10003": "访问已超出配额，请到控制台查看今日调用量",
	"10004": "单位时间内访问过于频繁，请稍后重试",
	"10005": "IP 已被封禁，请到控制台查看白名单设置",
	"10006": "请求参数不合法",
	"10007": "数字签名（sig）校验失败：config.json 里的 secret 与控制台的安全密钥不一致，或该 Key 不需要签名（删掉 secret 即可）",
	"10008": "Key 缺少绑定关系，请检查 Key 的服务平台设置",
	"10009": "Key 类型不匹配：请到 https://console.amap.com 申请【Web服务】类型的 Key（不是「Web端/JS API」），并替换 config.json 的 maps.amap.key",
	"10010": "IP 白名单限制：请把本机出口 IP 加入该 Key 的白名单，或删除白名单限制",
	"10011": "账号余额不足",
	"10012": "请求参数缺失或非法",
	"10013": "该 Key 无此接口权限，请在控制台为 Key 勾选对应服务",
	"20000": "请求参数非法",
	"20001": "请求被拒绝",
	"20003": "解析结果为空：坐标可能在境外或海上，无法获取地址",
	"30001": "服务处理失败",
	"30002": "请求次数超出上限",
	"30003": "服务响应超时，请重试",
}

// baiduErrMsg 百度错误码中文提示
func baiduErrMsg(status string) string {
	if known, ok := baiduStatusCN[status]; ok {
		return fmt.Sprintf("%s（status=%s）", known, status)
	}
	return fmt.Sprintf("百度接口返回异常（status=%s）", status)
}

var baiduStatusCN = map[string]string{
	"0":     "正常",
	"1":     "服务器内部错误",
	"2":     "请求参数非法",
	"3":     "权限校验失败：AK 不正确或不是「服务端」类型",
	"4":     "配额校验失败：当日调用次数已超限",
	"5":     "AK 不存在或非法（可能已被删除，可到回收站恢复）",
	"101":   "请求未携带 AK 参数",
	"102":   "缺少 MCODE 参数（移动端类型 AK 需要）",
	"200":   "APP 不存在，AK 有误，请到控制台核对",
	"201":   "APP 被自己禁用，请到控制台解禁",
	"202":   "APP 被管理员删除",
	"203":   "APP 类型错误：本接口需要「服务端」类型 AK（不是浏览器端/移动端）",
	"210":   "APP IP 校验失败：请把校验方式改为 SN 校验，或在 IP 白名单里填 0.0.0.0/0",
	"211":   "APP SN 校验失败：该 AK 开启了「SN 校验」，config.json 的 maps.baidu.sk 必须与控制台 Security Key 一致",
	"220":   "APP Referer 校验失败（浏览器类型 AK 才有此限制）",
	"230":   "APP Mcode 校验失败",
	"240":   "APP 服务被禁用：请到控制台为该 AK 勾选「逆地理编码 / 天气」等服务",
	"250":   "用户不存在",
	"251":   "用户被自己删除（未激活）",
	"252":   "用户被管理员删除",
	"260":   "服务不存在",
	"261":   "服务已下线",
	"302":   "天级配额超限",
	"401":   "当前并发量超过账号限额",
	"10001": "请求参数非法",
}

func strOf(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return fmt.Sprintf("%v", t)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", t)
	}
}

func numOf(v any) string {
	switch t := v.(type) {
	case float64:
		if t == math.Trunc(t) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%v", t)
	default:
		return strOf(v)
	}
}

// ================= 逆地理编码 =================

// reverseGeo 坐标 → 地址（自动选择服务商，失败自动切换另一个）
func reverseGeo(lat, lng float64, prefer string) (*GeoInfo, error) {
	if !mapServiceEnabled() {
		return nil, fmt.Errorf("地图服务未启用，请在 config.json 中配置密钥")
	}
	key := cacheKey(lat, lng) + "|" + prefer
	if v, ok := cacheGet(geoCache, key); ok {
		if g, ok := v.(*GeoInfo); ok {
			return g, nil
		}
	}

	p := pickProvider(prefer)
	if p == "" {
		return nil, fmt.Errorf("没有可用的地图服务，请检查 config.json 的 enabled 与密钥")
	}
	g, err := doReverseGeo(lat, lng, p)
	if err != nil {
		if alt := anotherProvider(p); alt != "" {
			if g2, err2 := doReverseGeo(lat, lng, alt); err2 == nil {
				g = g2
				err = nil
			}
		}
	}
	if err != nil {
		return nil, err
	}
	cacheSet(geoCache, key, g, 10*time.Minute)
	return g, nil
}

func doReverseGeo(lat, lng float64, provider string) (*GeoInfo, error) {
	switch provider {
	case "amap":
		return amapReverseGeo(lat, lng)
	case "baidu":
		return baiduReverseGeo(lat, lng)
	}
	return nil, fmt.Errorf("未知服务商 %s", provider)
}

// amapReverseGeo 高德逆地理编码（需先把 WGS-84 转成 GCJ-02）
func amapReverseGeo(lat, lng float64) (*GeoInfo, error) {
	glat, glng := wgs84ToGCJ02(lat, lng)
	data, err := amapGet("/v3/geocode/regeo", map[string]string{
		"location":   fmt.Sprintf("%.6f,%.6f", glng, glat),
		"extensions": "base",
		"output":     "JSON",
		"roadlevel":  "0",
	})
	if err != nil {
		return nil, err
	}
	if strOf(data["status"]) != "1" {
		return nil, fmt.Errorf("高德逆地理编码失败：%s", amapErrMsg(strOf(data["info"]), strOf(data["infocode"])))
	}
	rc, _ := data["regeocode"].(map[string]any)
	if rc == nil {
		return nil, fmt.Errorf("高德返回格式异常")
	}
	ac, _ := rc["addressComponent"].(map[string]any)
	g := &GeoInfo{Provider: "amap"}
	g.Formatted = strOf(rc["formatted_address"])
	if ac != nil {
		g.Province = strOf(ac["province"])
		g.City = strOf(ac["city"])
		g.District = strOf(ac["district"])
		g.Township = strOf(ac["township"])
		g.Adcode = strOf(ac["adcode"])
		if g.City == "" {
			g.City = g.Province
		}
	}
	if pois, ok := rc["pois"].([]any); ok && len(pois) > 0 {
		if p0, ok := pois[0].(map[string]any); ok {
			g.POI = strOf(p0["name"])
		}
	}
	return g, nil
}

// baiduReverseGeo 百度逆地理编码（支持 coordtype=wgs84ll 直接传入 GPS 坐标）
func baiduReverseGeo(lat, lng float64) (*GeoInfo, error) {
	data, err := baiduGet("/reverse_geocoding/v3/", map[string]string{
		"output":         "json",
		"coordtype":      "wgs84ll",
		"location":       fmt.Sprintf("%.6f,%.6f", lat, lng),
		"extensions_poi": "1",
	})
	if err != nil {
		return nil, err
	}
	if strOf(data["status"]) != "0" {
		return nil, fmt.Errorf("百度逆地理编码失败：%s", baiduErrMsg(strOf(data["status"])))
	}
	res, _ := data["result"].(map[string]any)
	if res == nil {
		return nil, fmt.Errorf("百度返回格式异常")
	}
	ac, _ := res["addressComponent"].(map[string]any)
	g := &GeoInfo{Provider: "baidu"}
	g.Formatted = strOf(res["formatted_address"])
	if ac != nil {
		g.Province = strOf(ac["province"])
		g.City = strOf(ac["city"])
		g.District = strOf(ac["district"])
		g.Adcode = strOf(ac["adcode"])
		g.Township = strOf(ac["street"])
	}
	if pois, ok := res["pois"].([]any); ok && len(pois) > 0 {
		if p0, ok := pois[0].(map[string]any); ok {
			g.POI = strOf(p0["name"])
		}
	}
	return g, nil
}

// ================= 天气 =================

func getWeather(lat, lng float64, prefer string) (*WeatherInfo, error) {
	if !weatherEnabled() {
		return nil, fmt.Errorf("天气功能未启用或地图服务未配置")
	}
	key := cacheKey(lat, lng) + "|" + prefer
	if v, ok := cacheGet(weatherCch, key); ok {
		if w, ok := v.(*WeatherInfo); ok {
			return w, nil
		}
	}

	// 先拿 adcode / 行政区名称
	g, err := reverseGeo(lat, lng, prefer)
	if err != nil {
		return nil, err
	}
	p := prefer
	if p == "" || p == "auto" || !providerReady(p) {
		p = weatherProvider()
	}
	if p == "" {
		p = g.Provider
	}

	w, err := doGetWeather(g, p)
	if err != nil {
		if alt := anotherProvider(p); alt != "" {
			if w2, err2 := doGetWeather(g, alt); err2 == nil {
				w = w2
				err = nil
			}
		}
	}
	if err != nil {
		return nil, err
	}
	cacheSet(weatherCch, key, w, 10*time.Minute)
	return w, nil
}

func doGetWeather(g *GeoInfo, provider string) (*WeatherInfo, error) {
	switch provider {
	case "amap":
		return amapWeather(g)
	case "baidu":
		return baiduWeather(g)
	}
	return nil, fmt.Errorf("未知服务商 %s", provider)
}

// amapWeather 高德天气（按 adcode 查询）
func amapWeather(g *GeoInfo) (*WeatherInfo, error) {
	adcode := g.Adcode
	if adcode == "" {
		return nil, fmt.Errorf("缺少 adcode，无法查询天气")
	}
	data, err := amapGet("/v3/weather/weatherInfo", map[string]string{
		"city":       adcode,
		"extensions": "base",
		"output":     "JSON",
	})
	if err != nil {
		return nil, err
	}
	if strOf(data["status"]) != "1" {
		return nil, fmt.Errorf("高德天气查询失败：%s", amapErrMsg(strOf(data["info"]), strOf(data["infocode"])))
	}
	lives, _ := data["lives"].([]any)
	if len(lives) == 0 {
		return nil, fmt.Errorf("高德天气返回为空")
	}
	lv, _ := lives[0].(map[string]any)
	if lv == nil {
		return nil, fmt.Errorf("高德天气格式异常")
	}
	return &WeatherInfo{
		Provider:    "amap",
		Province:    strOf(lv["province"]),
		City:        strOf(lv["city"]),
		District:    g.District,
		Adcode:      strOf(lv["adcode"]),
		Weather:     strOf(lv["weather"]),
		Temperature: strOf(lv["temperature"]),
		WindDir:     strOf(lv["winddirection"]),
		WindPower:   strOf(lv["windpower"]),
		Humidity:    strOf(lv["humidity"]),
		ReportTime:  strOf(lv["reporttime"]),
	}, nil
}

// baiduWeather 百度天气（按 district_id 查询，失败则用省市区名称重试）
func baiduWeather(g *GeoInfo) (*WeatherInfo, error) {
	parse := func(data map[string]any) (*WeatherInfo, error) {
		if strOf(data["status"]) != "0" {
			return nil, fmt.Errorf("百度天气查询失败：%s，%s", baiduErrMsg(strOf(data["status"])), strOf(data["message"]))
		}
		res, _ := data["result"].(map[string]any)
		if res == nil {
			return nil, fmt.Errorf("百度天气返回格式异常")
		}
		now, _ := res["now"].(map[string]any)
		loc, _ := res["location"].(map[string]any)
		w := &WeatherInfo{Provider: "baidu", District: g.District, Adcode: g.Adcode}
		if loc != nil {
			w.Province = strOf(loc["province"])
			w.City = strOf(loc["city"])
			w.District = strOf(loc["name"])
		}
		if now != nil {
			w.Weather = strOf(now["text"])
			w.Temperature = numOf(now["temp"])
			w.WindDir = strOf(now["wind_dir"])
			w.WindPower = strOf(now["wind_class"])
			w.Humidity = numOf(now["rh"])
		}
		w.ReportTime = time.Now().Format("2006-01-02 15:04:05")
		return w, nil
	}

	if g.Adcode != "" {
		data, err := baiduGet("/weather/v1/", map[string]string{
			"district_id": g.Adcode,
			"data_type":   "now",
			"output":      "json",
		})
		if err == nil {
			if w, perr := parse(data); perr == nil {
				return w, nil
			}
		}
	}
	// 回退：用行政区名称查询
	if g.City != "" {
		data, err := baiduGet("/weather/v1/", map[string]string{
			"province":  g.Province,
			"city":      g.City,
			"district":  g.District,
			"data_type": "now",
			"output":    "json",
		})
		if err != nil {
			return nil, err
		}
		return parse(data)
	}
	return nil, fmt.Errorf("缺少行政区信息，无法查询天气")
}

// ================= 自检诊断 =================

// MapDiag 单个服务商的自检结果
type MapDiag struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	GeoOK    bool   `json:"geoOk"`
	GeoMsg   string `json:"geoMsg"`
	Address  string `json:"address,omitempty"`
	Weather  bool   `json:"weatherOk"`
	WMsg     string `json:"weatherMsg"`
	Hint     string `json:"hint,omitempty"`
}

// selfTestMaps 逐个探测已启用的服务商，返回可操作的中文诊断
// lat/lng 为 0 时使用内置样本坐标（深圳南山）
func selfTestMaps(lat, lng float64) []MapDiag {
	if lat == 0 && lng == 0 {
		lat, lng = 22.543096, 114.057865
	}
	out := []MapDiag{}
	for _, p := range []string{"amap", "baidu"} {
		d := MapDiag{Provider: p, Name: mapProviderName(p), Enabled: providerReady(p)}
		if !d.Enabled {
			d.GeoMsg = "未启用或未填写密钥"
			out = append(out, d)
			continue
		}
		g, err := doReverseGeo(lat, lng, p)
		if err != nil {
			d.GeoMsg = err.Error()
			d.Hint = hintFor(p, err.Error())
		} else {
			d.GeoOK = true
			d.GeoMsg = "地址解析成功"
			d.Address = g.Formatted
			if w, werr := doGetWeather(g, p); werr != nil {
				d.WMsg = werr.Error()
			} else {
				d.Weather = true
				d.WMsg = fmt.Sprintf("%s %s %s℃", w.City, w.Weather, w.Temperature)
			}
		}
		out = append(out, d)
	}
	return out
}

// hintFor 根据错误信息给出修复建议
func hintFor(provider, msg string) string {
	switch {
	case strings.Contains(msg, "10009"), strings.Contains(msg, "Key 类型不匹配"):
		if provider == "amap" {
			return "请到 https://console.amap.com 新建应用并添加 Key，服务平台必须选【Web服务】（不是「Web端(JS API)」），然后填入 config.json 的 maps.amap.key 并重启服务"
		}
		return "请到 https://lbsyun.baidu.com/apiconsole 创建【服务端】类型的 AK，填入 config.json 的 maps.baidu.ak 并重启服务"
	case strings.Contains(msg, "10007"):
		return "该 Key 开启了数字签名：请确认 config.json 的 maps.amap.secret 与控制台「安全密钥」一致；若 Key 未开启签名，请把 secret 留空"
	case strings.Contains(msg, "211"), strings.Contains(msg, "SN 校验失败"):
		return "该 AK 在控制台选择了「SN 校验」：请把控制台显示的 Security Key 填入 config.json 的 maps.baidu.sk 并重启；若想免签名，可在控制台把校验方式改为「IP 白名单」并填 0.0.0.0/0，然后把 sk 留空"
	case strings.Contains(msg, "210"), strings.Contains(msg, "IP 校验失败"):
		return "IP 白名单限制：请到控制台把 IP 白名单改为 0.0.0.0/0，或改用「SN 校验」并填写 sk"
	case strings.Contains(msg, "240"), strings.Contains(msg, "服务被禁用"):
		return "请到百度控制台 → 应用管理 → 该 AK → 勾选启用「逆地理编码」与「天气」服务"
	case strings.Contains(msg, "203"), strings.Contains(msg, "类型错误"):
		return "请到 https://lbsyun.baidu.com/apiconsole 创建【服务端】类型的 AK（不是浏览器端/移动端），替换 config.json 的 maps.baidu.ak"
	case strings.Contains(msg, "102"):
		return "请确认 config.json 的 maps.baidu.sk 与控制台一致，或删除 sk 后重启"
	case strings.Contains(msg, "10010"), strings.Contains(msg, "白名单"):
		return "请到控制台删除 IP 白名单限制，或把本机公网出口 IP 加入白名单"
	case strings.Contains(msg, "10003"), strings.Contains(msg, "配额"):
		return "今日调用量已超限，请更换 Key 或次日重试"
	case strings.Contains(msg, "20003"), strings.Contains(msg, "为空"):
		return "该坐标可能在境外/海上，无法解析地址，属正常现象"
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "超时") || strings.Contains(msg, "deadline"):
		return "网络超时：请检查本机能否访问外网（restapi.amap.com / api.map.baidu.com）"
	case strings.Contains(msg, "请求参数"), strings.Contains(msg, "参数"):
		return "请求参数有误，请检查坐标是否合法"
	}
	return "详见上方错误信息"
}

// ================= 坐标系转换（WGS-84 → GCJ-02） =================
// 高德 REST 接口使用 GCJ-02 火星坐标，浏览器定位给出的是 WGS-84，需要转换

const (
	gcjPI   = 3.1415926535897932384626
	gcjA    = 6378245.0
	gcjEE   = 0.00669342162296594323
	gcjSemi = 6378245.0
)

func outOfChina(lat, lng float64) bool {
	return lng < 72.004 || lng > 137.8347 || lat < 0.8293 || lat > 55.8271
}

func transformLat(x, y float64) float64 {
	ret := -100.0 + 2.0*x + 3.0*y + 0.2*y*y + 0.1*x*y + 0.2*math.Sqrt(math.Abs(x))
	ret += (20.0*math.Sin(6.0*x*gcjPI) + 20.0*math.Sin(2.0*x*gcjPI)) * 2.0 / 3.0
	ret += (20.0*math.Sin(y*gcjPI) + 40.0*math.Sin(y/3.0*gcjPI)) * 2.0 / 3.0
	ret += (160.0*math.Sin(y/12.0*gcjPI) + 320*math.Sin(y*gcjPI/30.0)) * 2.0 / 3.0
	return ret
}

func transformLng(x, y float64) float64 {
	ret := 300.0 + x + 2.0*y + 0.1*x*x + 0.1*x*y + 0.1*math.Sqrt(math.Abs(x))
	ret += (20.0*math.Sin(6.0*x*gcjPI) + 20.0*math.Sin(2.0*x*gcjPI)) * 2.0 / 3.0
	ret += (20.0*math.Sin(x*gcjPI) + 40.0*math.Sin(x/3.0*gcjPI)) * 2.0 / 3.0
	ret += (150.0*math.Sin(x/12.0*gcjPI) + 300.0*math.Sin(x/30.0*gcjPI)) * 2.0 / 3.0
	return ret
}

// wgs84ToGCJ02 WGS-84 坐标转 GCJ-02（火星坐标）
func wgs84ToGCJ02(lat, lng float64) (float64, float64) {
	if outOfChina(lat, lng) {
		return lat, lng
	}
	dLat := transformLat(lng-105.0, lat-35.0)
	dLng := transformLng(lng-105.0, lat-35.0)
	radLat := lat / 180.0 * gcjPI
	magic := math.Sin(radLat)
	magic = 1 - gcjEE*magic*magic
	sqrtMagic := math.Sqrt(magic)
	dLat = (dLat * 180.0) / ((gcjSemi * (1 - gcjEE)) / (magic * sqrtMagic) * gcjPI)
	dLng = (dLng * 180.0) / (gcjA / sqrtMagic * math.Cos(radLat) * gcjPI)
	return lat + dLat, lng + dLng
}
