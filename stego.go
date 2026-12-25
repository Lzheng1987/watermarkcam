package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"sort"
)

// ============ LSB 隐写 ============

// 载荷格式: magic(4B) | version(1B) | dataLen(4B BE) | data | sha256(data)(32B)
// data 为 JSON 序列化的 StegoMeta

const (
	stegoMagic         = "WM1\x00"
	stegoVersion       = 1
	stegoHeaderLen     = 9                             // magic(4) + version(1) + dataLen(4)
	stegoTailLen       = 32                            // sha256(data)
	stegoTotalOverhead = stegoHeaderLen + stegoTailLen // 41
)

var errNoStego = errors.New("图片中未检测到隐写信息")

func toBits(data []byte) []bool {
	bits := make([]bool, 0, len(data)*8)
	for _, b := range data {
		for i := 7; i >= 0; i-- {
			bits = append(bits, (b>>i)&1 == 1)
		}
	}
	return bits
}

func fromBits(bits []bool) []byte {
	n := len(bits) / 8
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		var b byte
		for j := 0; j < 8; j++ {
			b <<= 1
			if bits[i*8+j] {
				b |= 1
			}
		}
		out[i] = b
	}
	return out
}

// embedLSB 将 payload 隐写进 RGBA 图的 RGB 最低位（容量不足时返回错误）
func embedLSB(img *image.RGBA, payload []byte) error {
	b := img.Bounds()
	pixelCount := b.Dx() * b.Dy()
	needBits := len(payload) * 8
	if pixelCount*3 < needBits {
		return fmt.Errorf("图片容量不足：需要 %d 像素，实际 %d", (needBits+2)/3, pixelCount)
	}
	bits := toBits(payload)
	idx := 0
	for y := b.Min.Y; y < b.Max.Y && idx < len(bits); y++ {
		for x := b.Min.X; x < b.Max.X && idx < len(bits); x++ {
			c := img.RGBAAt(x, y)
			for _, ch := range []*uint8{&c.R, &c.G, &c.B} {
				if idx >= len(bits) {
					break
				}
				if bits[idx] {
					*ch |= 1
				} else {
					*ch &^= 1
				}
				idx++
			}
			img.SetRGBA(x, y, c)
		}
	}
	return nil
}

// extractLSB 从图片中提取隐写载荷（校验魔数与 sha256）
func extractLSB(img image.Image) ([]byte, error) {
	b := img.Bounds()
	totalBitCap := b.Dx() * b.Dy() * 3
	if totalBitCap < (stegoHeaderLen+stegoTailLen)*8+8 {
		return nil, errNoStego
	}

	// 一次性读取全图所有 LSB 位（上限取实际像素所需）
	allBits := make([]bool, 0, totalBitCap)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			ch := pixelChannels(img, x, y)
			for _, v := range ch {
				allBits = append(allBits, v&1 == 1)
			}
		}
	}

	// 解析 header
	headerBytes := (stegoHeaderLen + stegoTailLen) * 8
	if len(allBits) < headerBytes {
		return nil, errNoStego
	}
	header := fromBits(allBits[:headerBytes])
	if string(header[0:4]) != stegoMagic {
		return nil, errNoStego
	}
	dataLen := int(binary.BigEndian.Uint32(header[5:9]))
	if dataLen <= 0 {
		return nil, errNoStego
	}
	totalLen := stegoHeaderLen + dataLen + stegoTailLen
	if totalLen*8 > len(allBits) {
		return nil, errNoStego
	}

	full := fromBits(allBits[:totalLen*8])
	payload := full[stegoHeaderLen : stegoHeaderLen+dataLen]
	sum := sha256.Sum256(payload)
	if !hmac.Equal(sum[:], full[stegoHeaderLen+dataLen:totalLen]) {
		return nil, errors.New("隐写数据校验失败（可能图片已被编辑）")
	}
	return payload, nil
}

// pixelChannels 返回像素的 R/G/B 8bit 通道（避免预乘 alpha 干扰最低位）
func pixelChannels(img image.Image, x, y int) [3]uint32 {
	switch im := img.(type) {
	case *image.NRGBA:
		c := im.NRGBAAt(x, y)
		return [3]uint32{uint32(c.R), uint32(c.G), uint32(c.B)}
	case *image.RGBA:
		c := im.RGBAAt(x, y)
		return [3]uint32{uint32(c.R), uint32(c.G), uint32(c.B)}
	default:
		r, g, b, _ := img.At(x, y).RGBA()
		return [3]uint32{r >> 8, g >> 8, b >> 8}
	}
}

// ============ StegoMeta 与签名 ============

// StegoMeta 隐写携带的元数据（也是防伪签名对象）
type StegoMeta struct {
	App        string  `json:"app"`
	Version    string  `json:"version"`
	PhotoID    string  `json:"photoId"`
	ShotAt     string  `json:"shotAt"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
	Location   string  `json:"location"`
	Device     string  `json:"device"`
	Sha256     string  `json:"sha256"` // 隐写后图片（最终 PNG）的哈希
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	CreatedAt  string  `json:"createdAt"`
	CustomText string  `json:"customText"`        // 自定义水印文字（多行 \n 分隔），参与签名
	Weather    string  `json:"weather,omitempty"` // 拍摄时天气（可选，非空才参与签名，保证旧照片兼容）
	Sig        string  `json:"sig"`               // HMAC-SHA256(规范化meta) hex
}

// signMeta 对元数据签名（不包含 sig 字段）
func signMeta(m *StegoMeta) (string, error) {
	sigInput, err := canonicalMetaJSON(m)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write(sigInput)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// verifyMetaSig 校验元数据签名
func verifyMetaSig(m *StegoMeta) bool {
	if m == nil || m.Sig == "" {
		return false
	}
	sigInput, err := canonicalMetaJSON(m)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write(sigInput)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(m.Sig))
}

// canonicalMetaJSON 生成签名用的规范化 JSON（key 排序）
func canonicalMetaJSON(m *StegoMeta) ([]byte, error) {
	tmp := map[string]any{
		"app":        m.App,
		"version":    m.Version,
		"photoId":    m.PhotoID,
		"shotAt":     m.ShotAt,
		"latitude":   m.Latitude,
		"longitude":  m.Longitude,
		"location":   m.Location,
		"customText": m.CustomText,
		"device":     m.Device,
		"sha256":     m.Sha256,
		"width":      m.Width,
		"height":     m.Height,
		"createdAt":  m.CreatedAt,
	}
	// weather 为可选字段：仅在非空时纳入签名，保证 v1.6 之前生成的照片仍可验真
	if m.Weather != "" {
		tmp["weather"] = m.Weather
	}
	keys := make([]string, 0, len(tmp))
	for k := range tmp {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb []byte
	sb = append(sb, '{')
	for i, k := range keys {
		if i > 0 {
			sb = append(sb, ',')
		}
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(tmp[k])
		sb = append(sb, kb...)
		sb = append(sb, ':')
		sb = append(sb, vb...)
	}
	sb = append(sb, '}')
	return sb, nil
}
