package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// newID 生成随机 32 位十六进制 ID（无需外部依赖）
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// writeJSON 输出 JSON 响应
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// decodeUploadImage 读取上传的图片文件并解码
func decodeUploadImage(file io.Reader) (image.Image, error) {
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("无法解析图片（支持 PNG/JPG/GIF）：%v", err)
	}
	return img, nil
}

// ============ 上传：生成水印照片 ============

type uploadRequest struct {
	ShotAt       string            `json:"shotAt"`       // 拍摄时间 "2006-01-02 15:04:05"
	Latitude     float64           `json:"latitude"`     // 纬度
	Longitude    float64           `json:"longitude"`    // 经度
	LocationText string            `json:"locationText"` // 地址文本
	DeviceInfo   string            `json:"deviceInfo"`   // 设备信息
	Settings     WatermarkSettings `json:"settings"`     // 水印设置
}

func handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil { // 64MB
		writeErr(w, http.StatusBadRequest, "请求体过大或格式错误")
		return
	}

	// 原图文件
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少图片文件字段 file")
		return
	}
	defer file.Close()

	img, err := decodeUploadImage(file)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	// 元数据（前端以 JSON 字段传入）
	req := uploadRequest{
		ShotAt:   r.FormValue("shotAt"),
		DeviceInfo: r.FormValue("deviceInfo"),
		Settings: defaultSettings(),
	}
	if latStr := r.FormValue("latitude"); latStr != "" {
		req.Latitude, _ = strconv.ParseFloat(latStr, 64)
	}
	if lngStr := r.FormValue("longitude"); lngStr != "" {
		req.Longitude, _ = strconv.ParseFloat(lngStr, 64)
	}
	req.LocationText = r.FormValue("locationText")
	if s := r.FormValue("settings"); s != "" {
		var ws WatermarkSettings
		if err := json.Unmarshal([]byte(s), &ws); err == nil {
			req.Settings = ws
		}
	}

	id := newID()
	now := time.Now()
	shotAt := req.ShotAt
	if shotAt == "" {
		shotAt = now.Format("2006-01-02 15:04:05")
	}

	photo := Photo{
		ID:           id,
		ShotAt:       shotAt,
		Latitude:     req.Latitude,
		Longitude:    req.Longitude,
		LocationText: req.LocationText,
		DeviceInfo:   req.DeviceInfo,
		CreatedAt:    now.Format(time.RFC3339),
	}
	b := img.Bounds()
	photo.Width = b.Dx()
	photo.Height = b.Dy()

	// 1. 绘制水印
	watermarked, err := applyWatermark(img, photo, req.Settings)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "水印渲染失败: "+err.Error())
		return
	}

	// 2. 构造隐写元数据：先计算水印图（隐写前）哈希，再签名，再嵌入
	baseHash := sha256.Sum256(pngEncode(watermarked))
	meta := StegoMeta{
		App:       AppName,
		Version:   AppVersion,
		PhotoID:   id,
		ShotAt:    shotAt,
		Latitude:  req.Latitude,
		Longitude: req.Longitude,
		Location:  req.LocationText,
		Device:    req.DeviceInfo,
		Width:     photo.Width,
		Height:    photo.Height,
		CreatedAt: photo.CreatedAt,
		Sha256:    hex.EncodeToString(baseHash[:]), // 水印图（隐写前）哈希
	}
	sig, err := signMeta(&meta)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "签名失败")
		return
	}
	meta.Sig = sig

	payload, err := json.Marshal(meta)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "元数据序列化失败")
		return
	}
	if err := embedLSB(watermarked, buildStegoPayload(payload)); err != nil {
		writeErr(w, http.StatusInternalServerError, "隐写嵌入失败: "+err.Error())
		return
	}

	// 3. 最终交付文件（含隐写）的哈希，写入数据库用于精确比对
	photo.FileName = id + ".png"
	photo.ThumbName = id + "_thumb.jpg"
	photo.PHash = hex.EncodeToString(phash(watermarked))
	photo.WatermarkSettings = marshalJSON(req.Settings)
	finalBytes := pngEncode(watermarked)
	finalHash := sha256.Sum256(finalBytes)
	photo.Sha256 = hex.EncodeToString(finalHash[:])
	fullMetaBytes, _ := json.Marshal(meta)
	photo.StegoData = string(fullMetaBytes)

	if err := os.WriteFile(filepath.Join(photoDir, photo.FileName), pngEncode(watermarked), 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存图片失败: "+err.Error())
		return
	}
	thumb := makeThumb(watermarked, 480)
	if err := os.WriteFile(filepath.Join(thumbDir, photo.ThumbName), jpegEncode(thumb, 80), 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存缩略图失败: "+err.Error())
		return
	}

	// 4. 存库
	if err := insertPhoto(&photo); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入数据库失败: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, photo)
}

// buildStegoPayload 组装 LSB 载荷（magic + version + len + data + sha256）
func buildStegoPayload(data []byte) []byte {
	total := stegoHeaderLen + len(data)
	payload := make([]byte, 0, total)
	payload = append(payload, []byte(stegoMagic)...)
	payload = append(payload, stegoVersion)
	payload = append(payload, byte(len(data)>>24), byte(len(data)>>16), byte(len(data)>>8), byte(len(data)))
	payload = append(payload, data...)
	sum := sha256.Sum256(data)
	payload = append(payload, sum[:]...)
	return payload
}

// ============ 服务端相册存储（config.json: storage.mode = "server"） ============

// handlePhotoStore 接收「前端已渲染水印并完成隐写」的照片本体，保存到服务端相册。
// multipart: file = PNG 图片；meta = StegoMeta JSON（含服务端签名）；settings = 水印设置 JSON（可选）
// 服务端模式下的照片会写入 assets/photos + SQLite，并计算 pHash / 最终文件 SHA-256，
// 之后既可用 /api/verify-meta 比对元数据，也可用 /api/verify 做图像级比对。
func handlePhotoStore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	if !serverStorage() {
		writeErr(w, http.StatusConflict,
			"当前配置为「浏览器本地存储」，服务端不接收照片本体。请在 config.json 中把 storage.mode 改为 \"server\" 并重启后再试")
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil { // 64MB
		writeErr(w, http.StatusBadRequest, "请求体过大或格式错误（上限 64MB）")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少图片文件字段 file")
		return
	}
	defer file.Close()

	img, err := decodeUploadImage(file)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	var meta StegoMeta
	if s := r.FormValue("meta"); s != "" {
		if err := json.Unmarshal([]byte(s), &meta); err != nil {
			writeErr(w, http.StatusBadRequest, "meta 字段不是合法 JSON：" + err.Error())
			return
		}
	}
	id := strings.TrimSpace(meta.PhotoID)
	if id == "" {
		id = newID()
	}
	meta.PhotoID = id
	// 带签名则先验签，避免上传未经本服务签发的元数据
	if meta.Sig != "" && !verifyMetaSig(&meta) {
		writeErr(w, http.StatusBadRequest, "元数据签名无效，拒绝保存到服务端相册")
		return
	}
	if old, err := getPhotoByID(id); err == nil && old.ID != "" {
		writeErr(w, http.StatusConflict, "该照片已存在于服务端相册（photoId="+id+"）")
		return
	}

	b := img.Bounds()
	if meta.Width == 0 {
		meta.Width = b.Dx()
	}
	if meta.Height == 0 {
		meta.Height = b.Dy()
	}
	if meta.CreatedAt == "" {
		meta.CreatedAt = time.Now().Format(time.RFC3339)
	}

	// 统一重新编码为 PNG：像素无损（隐写信息保留），且与 /api/verify 的哈希口径一致
	pngBytes := pngEncode(img)
	if len(pngBytes) == 0 {
		writeErr(w, http.StatusInternalServerError, "图片编码失败")
		return
	}
	sum := sha256.Sum256(pngBytes)

	photo := Photo{
		ID:                id,
		FileName:          id + ".png",
		ThumbName:         id + "_thumb.jpg",
		Width:             b.Dx(),
		Height:            b.Dy(),
		Sha256:            hex.EncodeToString(sum[:]), // 服务端保存的最终 PNG 哈希
		PHash:             hex.EncodeToString(phash(img)),
		ShotAt:            meta.ShotAt,
		Latitude:          meta.Latitude,
		Longitude:         meta.Longitude,
		LocationText:      meta.Location,
		DeviceInfo:        meta.Device,
		WatermarkSettings: strings.TrimSpace(r.FormValue("settings")),
		StegoData:         marshalJSON(meta),
		CreatedAt:         meta.CreatedAt,
	}
	if photo.ShotAt == "" {
		photo.ShotAt = time.Now().Format("2006-01-02 15:04:05")
	}
	if photo.WatermarkSettings == "" {
		photo.WatermarkSettings = marshalJSON(defaultSettings())
	}

	if err := os.WriteFile(filepath.Join(photoDir, photo.FileName), pngBytes, 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存图片失败: "+err.Error())
		return
	}
	if err := os.WriteFile(filepath.Join(thumbDir, photo.ThumbName), jpegEncode(makeThumb(img, 480), 80), 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存缩略图失败: "+err.Error())
		return
	}
	if err := insertPhoto(&photo); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入数据库失败: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"id":       id,
		"photo":    photo,
		"url":      "/assets/photos/" + photo.FileName,
		"thumbUrl": "/assets/thumbs/" + photo.ThumbName,
	})
}

// ============ 列表 / 详情 / 删除 ============

func handlePhotos(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	list, total, err := listPhotos(page, pageSize)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": list})
}

func handlePhotoDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/photos/")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "缺少照片 ID")
		return
	}
	p, err := getPhotoByID(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "照片不存在")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func handleDeletePhoto(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/photos/")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "缺少照片 ID")
		return
	}
	files, err := deletePhoto(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "照片不存在")
		return
	}
	for _, f := range files {
		_ = os.Remove(filepath.Join(photoDir, f))
		_ = os.Remove(filepath.Join(thumbDir, f))
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ============ 验真 ============

func handleVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体过大或格式错误")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少图片文件字段 file")
		return
	}
	defer file.Close()
	img, err := decodeUploadImage(file)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res := verifyPhoto(img)
	writeJSON(w, http.StatusOK, res)
}

// ============ 统计 ============

func handleStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, getStats())
}

// ============ 前端本地模式：签名 / 登记 / 元数据验真 ============
// 照片本体在前端（IndexedDB）保存，服务端只处理元数据与签名，不上传图片。

type metaBody struct {
	Meta StegoMeta `json:"meta"`
}

// handleSign 为前端生成的隐写元数据签发 HMAC 防伪签名
func handleSign(w http.ResponseWriter, r *http.Request) {
	var body metaBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Meta.PhotoID == "" {
		writeErr(w, http.StatusBadRequest, "请求格式错误，需要 {\"meta\":{...}} 且 photoId 非空")
		return
	}
	sig, err := signMeta(&body.Meta)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "签名失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"sig": sig})
}

// handleRegister 登记照片元数据（不含图片文件），供后续验真比对
func handleRegister(w http.ResponseWriter, r *http.Request) {
	var body metaBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Meta.PhotoID == "" {
		writeErr(w, http.StatusBadRequest, "请求格式错误，需要 {\"meta\":{...}} 且 photoId 非空")
		return
	}
	m := body.Meta
	// 若带签名则先验签，防止随意登记
	if m.Sig != "" && !verifyMetaSig(&m) {
		writeErr(w, http.StatusBadRequest, "元数据签名无效，拒绝登记")
		return
	}
	now := time.Now()
	photo := Photo{
		ID:           m.PhotoID,
		FileName:     m.PhotoID + ".local.png", // 占位：前端本地保存，无服务端文件
		ThumbName:    "",
		Width:        m.Width,
		Height:       m.Height,
		Sha256:       m.Sha256,
		PHash:        "",
		ShotAt:       m.ShotAt,
		Latitude:     m.Latitude,
		Longitude:    m.Longitude,
		LocationText: m.Location,
		DeviceInfo:   m.Device,
		StegoData:    marshalJSON(m),
		CreatedAt:    now.Format(time.RFC3339),
	}
	if err := insertPhoto(&photo); err != nil {
		writeErr(w, http.StatusInternalServerError, "登记失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "photoId": m.PhotoID})
}

// handleVerifyMeta 验真：前端提取隐写元数据后，仅上传元数据与服务端记录比对
func handleVerifyMeta(w http.ResponseWriter, r *http.Request) {
	var body metaBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Meta.PhotoID == "" {
		writeErr(w, http.StatusBadRequest, "请求格式错误，需要 {\"meta\":{...}} 且 photoId 非空")
		return
	}
	res := verifyMetaByRecord(&body.Meta)
	writeJSON(w, http.StatusOK, res)
}

// ============ 健康检查 ============

func handlePing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "app": AppName, "version": AppVersion, "time": time.Now().Format(time.RFC3339),
	})
}
