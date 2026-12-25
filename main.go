package main

import (
	"crypto/tls"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	AppName    = "水印相机"
	AppVersion = "1.0.1"
)

//go:embed web
var webFS embed.FS

var (
	httpPort  = 0     // HTTP 端口，0 = 不启用（默认仅 HTTPS，摄像头需安全上下文）
	httpsPort = 10002 // HTTPS 端口（内置自签名证书，支持摄像头）
	dataDir   string
	photoDir  string
	thumbDir  string
	dbPath    string
	secretKey string // 防伪签名密钥
)

func main() {
	flagHTTP := flag.Int("port", httpPort, "HTTP 监听端口（0 = 不启用，默认仅 HTTPS）")
	flagHTTPS := flag.Int("https-port", httpsPort, "HTTPS 监听端口（内置自签名证书）")
	flagSecret := flag.String("secret", "", "防伪签名密钥（默认随机生成并持久化，部署时建议固定）")
	flag.Parse()

	httpPort = *flagHTTP
	httpsPort = *flagHTTPS

	// 初始化目录
	dataDir = filepath.Join(".", "data")
	photoDir = filepath.Join(".", "assets", "photos")
	thumbDir = filepath.Join(".", "assets", "thumbs")
	for _, d := range []string{dataDir, photoDir, thumbDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			log.Fatalf("创建目录 %s 失败: %v", d, err)
		}
	}

	// 签名密钥：优先 flag → 环境变量 → 持久化随机密钥
	secretKey = *flagSecret
	if secretKey == "" {
		secretKey = os.Getenv("WATERMARK_SECRET")
	}
	if secretKey == "" {
		secretKey = loadOrCreateSecret(filepath.Join(dataDir, "secret.key"))
	}

	// 加载配置文件（与 exe 同级的 config.json）
	_ = loadConfig()

	// 初始化数据库
	dbPath = filepath.Join(dataDir, "watermark.db")
	if err := initDB(dbPath); err != nil {
		log.Fatalf("初始化数据库失败: %v", err)
	}

	// 加载/生成内置自签名证书（HTTPS 用）
	tlsCert, err := loadOrCreateTLS(dataDir)
	if err != nil {
		log.Fatalf("生成 TLS 证书失败: %v", err)
	}

	mux := http.NewServeMux()

	// API
	mux.HandleFunc("GET /api/ping", handlePing)
	mux.HandleFunc("GET /api/stats", handleStats)
	mux.HandleFunc("POST /api/upload", handleUpload)
	mux.HandleFunc("GET /api/photos", handlePhotos)
	// 服务端相册模式（storage.mode = server）：照片本体上传保存到服务端
	mux.HandleFunc("POST /api/photos/store", handlePhotoStore)
	mux.HandleFunc("GET /api/photos/{id}", handlePhotoDetail)
	mux.HandleFunc("DELETE /api/photos/{id}", handleDeletePhoto)
	mux.HandleFunc("POST /api/verify", handleVerify)
	// 前端本地模式（照片不上传，仅元数据）
	mux.HandleFunc("POST /api/sign", handleSign)
	mux.HandleFunc("POST /api/register", handleRegister)
	mux.HandleFunc("POST /api/verify-meta", handleVerifyMeta)
	// 地图 / 天气（密钥仅服务端持有）
	mux.HandleFunc("GET /api/config", handleConfig)
	mux.HandleFunc("GET /api/geo/reverse", handleReverseGeo)
	mux.HandleFunc("GET /api/weather", handleWeather)
	mux.HandleFunc("GET /api/maps/selftest", handleMapSelfTest)
	mux.HandleFunc("GET /cert", handleCert)

	// 静态资源：照片与缩略图
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.Dir("assets"))))

	// 内嵌前端
	webSub, _ := fs.Sub(webFS, "web")
	mux.Handle("/", http.FileServer(http.FS(webSub)))

	handler := logMiddleware(mux)

	// HTTP 服务（可选，默认关闭）
	var httpLn net.Listener
	if httpPort > 0 {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", httpPort))
		if err != nil {
			log.Fatalf("HTTP 端口 %d 被占用: %v", httpPort, err)
		}
		httpLn = ln
	}

	// HTTPS 服务
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
		MinVersion:   tls.VersionTLS12,
	}
	httpsLn, err := tls.Listen("tcp", fmt.Sprintf(":%d", httpsPort), tlsConfig)
	if err != nil {
		log.Fatalf("HTTPS 端口 %d 被占用: %v", httpsPort, err)
	}

	log.Printf("==============================================")
	log.Printf("  %s v%s 已启动", AppName, AppVersion)
	log.Printf("  访问地址:  https://localhost:%d  ← 摄像头可用（首次需信任自签名证书）", httpsPort)
	if httpPort > 0 {
		log.Printf("  HTTP(可选): http://localhost:%d（摄像头不可用，仅兼容访问）", httpPort)
	}
	printLANAddrs(httpPort, httpsPort)
	log.Printf("  数据目录:    %s", dataDir)
	log.Printf("  防伪密钥:    %s", secretKey)
	logConfigStatus()
	log.Printf("==============================================")

	if httpLn != nil {
		go func() {
			log.Printf("HTTP 服务监听 %s", httpLn.Addr())
			if err := http.Serve(httpLn, handler); err != nil {
				log.Fatalf("HTTP 服务异常退出: %v", err)
			}
		}()
	}

	log.Printf("HTTPS 服务监听 %s", httpsLn.Addr())
	if err := http.Serve(httpsLn, handler); err != nil {
		log.Fatalf("HTTPS 服务异常退出: %v", err)
	}
}

// loadOrCreateSecret 读取或生成持久化密钥
func loadOrCreateSecret(path string) string {
	if data, err := os.ReadFile(path); err == nil && len(data) >= 16 {
		return string(data)
	}
	key := "wmc-" + newID() + newID()
	_ = os.WriteFile(path, []byte(key), 0600)
	return key
}

// printLANAddrs 打印局域网访问地址（方便手机同网段访问）
func printLANAddrs(httpPort, httpsPort int) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				if ip4 := ipnet.IP.To4(); ip4 != nil {
					log.Printf("  局域网 HTTPS: https://%s:%d（手机拍照请在浏览器输入，需信任证书）", ip4.String(), httpsPort)
					if httpPort > 0 {
						log.Printf("  局域网 HTTP:  http://%s:%d（摄像头不可用）", ip4.String(), httpPort)
					}
				}
			}
		}
	}
}

// logMiddleware 简易访问日志
func logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		// 只记录 API 与资源访问
		if !strings.HasPrefix(r.URL.Path, "/assets/") {
			log.Printf("[%s] %s %s", remoteIP(r), r.Method, r.URL.Path)
		}
	})
}

func remoteIP(r *http.Request) string {
	if ip := r.Header.Get("X-Forwarded-For"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
