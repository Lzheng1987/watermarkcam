package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

var errBadLatLng = errors.New("经纬度参数无效，需要 lat 与 lng（例如 lat=22.543096&lng=114.057865）")

// ============ 地图 / 天气 接口（密钥仅在服务端使用） ============

// handleConfig 下发前端可用能力开关（不含任何密钥）
func handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, publicConfig())
}

// handleReverseGeo 逆地理编码：坐标 → 地址名称
// GET /api/geo/reverse?lat=22.543096&lng=114.057865[&provider=amap|baidu]
func handleReverseGeo(w http.ResponseWriter, r *http.Request) {
	lat, lng, err := parseLatLng(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	g, err := reverseGeo(lat, lng, strings.TrimSpace(r.URL.Query().Get("provider")))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"provider": mapProviderName(g.Provider),
		"result":   g,
	})
}

// handleWeather 天气查询（实况）
// GET /api/weather?lat=22.543096&lng=114.057865[&provider=amap|baidu]
func handleWeather(w http.ResponseWriter, r *http.Request) {
	lat, lng, err := parseLatLng(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := getWeather(lat, lng, strings.TrimSpace(r.URL.Query().Get("provider")))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"provider": mapProviderName(info.Provider),
		"result":   info,
	})
}

// handleCert 下载自签名证书（手机安装为 CA 后访问 https 不再报"证书不受信任"）
// GET /cert
func handleCert(w http.ResponseWriter, r *http.Request) {
	if len(serverCertPEM) == 0 {
		writeErr(w, http.StatusNotFound, "证书尚未生成")
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="watermarkcam-ca.crt"`)
	w.Write(serverCertPEM)
}

// handleMapSelfTest 地图服务自检，返回每个服务商的可用性与可操作修复建议
// GET /api/maps/selftest[?lat=&lng=]
func handleMapSelfTest(w http.ResponseWriter, r *http.Request) {
	lat, lng := 0.0, 0.0
	if q := r.URL.Query(); q.Get("lat") != "" && q.Get("lng") != "" {
		if la, e1 := strconv.ParseFloat(q.Get("lat"), 64); e1 == nil {
			if ln, e2 := strconv.ParseFloat(q.Get("lng"), 64); e2 == nil {
				lat, lng = la, ln
			}
		}
	}
	diags := selfTestMaps(lat, lng)
	ok := false
	for _, d := range diags {
		if d.GeoOK {
			ok = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       ok,
		"enabled":  mapServiceEnabled(),
		"provider": pickProvider(""),
		"items":    diags,
	})
}

func parseLatLng(r *http.Request) (float64, float64, error) {
	q := r.URL.Query()
	lat, err1 := strconv.ParseFloat(q.Get("lat"), 64)
	lng, err2 := strconv.ParseFloat(q.Get("lng"), 64)
	if err1 != nil || err2 != nil {
		// 兼容 lon / longitude 写法
		if lngStr := q.Get("lon"); lngStr != "" {
			lng, err2 = strconv.ParseFloat(lngStr, 64)
		} else if lngStr := q.Get("longitude"); lngStr != "" {
			lng, err2 = strconv.ParseFloat(lngStr, 64)
		}
	}
	if err1 != nil || err2 != nil {
		return 0, 0, errBadLatLng
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return 0, 0, errBadLatLng
	}
	return lat, lng, nil
}
