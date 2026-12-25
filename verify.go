package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"time"
)

// VerifyResult 验真结果
type VerifyResult struct {
	Verdict         string     `json:"verdict"` // genuine | reencoded | tampered | forged | no_stego
	VerdictLabel    string     `json:"verdictLabel"`
	Message         string     `json:"message"`
	ExtractedMeta   *StegoMeta `json:"extractedMeta,omitempty"`
	DbRecord        *Photo     `json:"dbRecord,omitempty"`
	HashMatch       bool       `json:"hashMatch"`
	MetaConsistent  bool       `json:"metaConsistent"`
	PHashSimilarity float64    `json:"phashSimilarity"`
	UploadedHash    string     `json:"uploadedHash"`
	VerifiedAt      string     `json:"verifiedAt"`
}

// verifyPhoto 验真主流程：
// 1. 提取隐写 + 校验魔数与内嵌校验和
// 2. HMAC 验签（确认由本服务生成，防伪造）
// 3. SHA-256 与数据库记录比对（检测转码/修改）
// 4. pHash 感知哈希相似度（内容级篡改检测）
func verifyPhoto(uploaded image.Image) *VerifyResult {
	res := &VerifyResult{
		VerifiedAt:      time.Now().Format(time.RFC3339),
		PHashSimilarity: -1,
	}

	// 当前图哈希
	hash := sha256.Sum256(imageBytes(uploaded))
	res.UploadedHash = hex.EncodeToString(hash[:])

	payload, err := extractLSB(uploaded)
	if err != nil {
		if errors.Is(err, errNoStego) {
			res.Verdict = "no_stego"
			res.VerdictLabel = "未检测到隐写信息"
			res.Message = "该图片不含本工具的隐写验证信息，可能：① 非本工具生成；② 经过有损压缩（如微信/QQ传输）；③ 图片被裁剪或重新保存。请上传从本工具导出的 PNG 原图进行验证。"
		} else {
			res.Verdict = "corrupt"
			res.VerdictLabel = "隐写数据损坏"
			res.Message = "图片中检测到隐写痕迹，但隐写数据校验失败：图片很可能被编辑、裁剪或二次保存过，不能作为原始证据。"
		}
		insertVerifyLog("", "", res.Verdict, res.Message)
		return res
	}

	var meta StegoMeta
	if err := json.Unmarshal(payload, &meta); err != nil {
		res.Verdict = "corrupt"
		res.VerdictLabel = "隐写数据损坏"
		res.Message = "成功提取到隐写信息，但数据无法解析，图片可能被非预期方式修改。"
		insertVerifyLog("", "", res.Verdict, res.Message)
		return res
	}
	res.ExtractedMeta = &meta

	// HMAC 验签
	if !verifyMetaSig(&meta) {
		res.Verdict = "forged"
		res.VerdictLabel = "伪造/篡改"
		res.Message = "提取到隐写信息，但防伪签名校验失败：该图片的元数据被第三方修改过，或并非由本服务生成。"
		insertVerifyLog(meta.PhotoID, "", res.Verdict, res.Message)
		return res
	}

	// 查数据库记录
	dbRecord, dbErr := getPhotoByID(meta.PhotoID)
	if dbErr == nil {
		res.DbRecord = dbRecord
	}

	// 哈希比对：上传文件与数据库最终交付文件哈希精确比对
	res.HashMatch = dbRecord != nil && dbRecord.Sha256 != "" && dbRecord.Sha256 == res.UploadedHash

	// 元数据一致性（与数据库记录比对）
	res.MetaConsistent = metaConsistent(&meta, dbRecord)

	// 感知哈希相似度（与数据库图对比）
	var sim float64 = -1
	if dbRecord != nil && dbRecord.PHash != "" {
		if dbPHash, err := hex.DecodeString(dbRecord.PHash); err == nil && len(dbPHash) == 8 {
			cur := phash(uploaded)
			sim = 100.0 * (1 - float64(hammingDistance(dbPHash, cur))/64)
			res.PHashSimilarity = math.Round(sim*10) / 10
		}
	}

	switch {
	case dbRecord == nil:
		res.Verdict = "genuine"
		res.VerdictLabel = "隐写验证通过 · 数据库无记录"
		res.Message = "隐写信息完整且防伪签名有效，图片自生成后未经任何有损处理。但数据库中未找到对应记录（记录可能已被清理，或验真服务与生成服务不是同一实例）。"
	case res.HashMatch && res.MetaConsistent:
		res.Verdict = "genuine"
		res.VerdictLabel = "验证通过 · 原始真品"
		res.Message = "图片哈希与生成记录完全一致，隐写元数据完整且签名有效。确认该图片是水印相机生成的原版，未被任何编辑或转码。"
	case res.HashMatch:
		res.Verdict = "genuine"
		res.VerdictLabel = "验证通过 · 原始真品"
		res.Message = "图片哈希匹配，签名有效。数据库记录存在但部分元数据不一致，隐写内容自洽，未被修改。"
	default:
		// 哈希不一致：被转码或编辑
		if res.PHashSimilarity >= 90 {
			res.Verdict = "reencoded"
			res.VerdictLabel = "内容一致 · 已转码"
			res.Message = fmt.Sprintf("图片被重新编码过（相似度 %.1f%%），像素数据发生变化、隐写信息可能已受损，但画面内容与原件高度一致。常用于微信/QQ传输后的图片。", res.PHashSimilarity)
		} else if res.PHashSimilarity >= 0 {
			res.Verdict = "tampered"
			res.VerdictLabel = "内容被修改"
			res.Message = fmt.Sprintf("图片与原件相似度仅 %.1f%%，画面内容已被编辑或替换，不能作为原始证据。", res.PHashSimilarity)
		} else {
			res.Verdict = "modified"
			res.VerdictLabel = "无法比对内容"
			res.Message = "图片哈希与生成记录不一致，且数据库中未找到对应原件进行内容比对。隐写签名有效，但该图经过了修改或转码。"
		}
	}
	insertVerifyLog(meta.PhotoID, "", res.Verdict, res.Message)
	return res
}

// metaConsistent 检查隐写元数据与数据库记录是否一致（含自定义水印文字）
func metaConsistent(m *StegoMeta, p *Photo) bool {
	if p == nil {
		return false
	}
	if m.ShotAt != p.ShotAt {
		return false
	}
	if m.Width != p.Width || m.Height != p.Height {
		return false
	}
	if math.Abs(m.Latitude-p.Latitude) > 0.000001 || math.Abs(m.Longitude-p.Longitude) > 0.000001 {
		return false
	}
	// 自定义水印文字比对（登记时存于 stego_data）
	if p.StegoData != "" {
		var dbMeta StegoMeta
		if err := json.Unmarshal([]byte(p.StegoData), &dbMeta); err == nil {
			if dbMeta.CustomText != m.CustomText {
				return false
			}
			// 地址 / 天气为可选字段：仅在登记时存在的情况下比对
			if dbMeta.Location != "" && dbMeta.Location != m.Location {
				return false
			}
			if dbMeta.Weather != "" && dbMeta.Weather != m.Weather {
				return false
			}
		}
	}
	return true
}

// verifyMetaByRecord 前端模式验真：仅凭隐写提取的元数据 + 服务端登记记录比对
// 判定依赖：HMAC 验签（防伪造）+ 数据库记录存在性与字段一致性
func verifyMetaByRecord(m *StegoMeta) *VerifyResult {
	res := &VerifyResult{
		ExtractedMeta: m,
		VerifiedAt:    time.Now().Format(time.RFC3339),
	}

	// 1. HMAC 验签：确认由本服务签发（防伪造）
	if !verifyMetaSig(m) {
		res.Verdict = "forged"
		res.VerdictLabel = "伪造/篡改"
		res.Message = "隐写元数据的防伪签名校验失败：该图片的元数据被第三方修改过，或并非由本服务签发。"
		insertVerifyLog(m.PhotoID, "", res.Verdict, res.Message)
		return res
	}

	// 2. 查数据库登记记录比对
	dbRecord, err := getPhotoByID(m.PhotoID)
	if err != nil {
		res.Verdict = "genuine"
		res.VerdictLabel = "隐写验证通过 · 服务端无登记"
		res.Message = "隐写信息完整且防伪签名有效，图片自生成后未经任何有损处理。但服务端无该照片的登记记录（登记可能未完成，或与登记服务不是同一实例）。"
		insertVerifyLog(m.PhotoID, "", res.Verdict, res.Message)
		return res
	}
	res.DbRecord = dbRecord
	res.MetaConsistent = metaConsistent(m, dbRecord)

	if res.MetaConsistent {
		res.Verdict = "genuine"
		res.VerdictLabel = "验证通过 · 原始真品"
		res.Message = "隐写元数据完整、防伪签名有效，且与服务端登记记录完全一致。确认该照片是水印相机生成的原版，未经修改。"
	} else {
		res.Verdict = "modified"
		res.VerdictLabel = "元数据不一致"
		res.Message = "防伪签名有效（未遭有损处理），但隐写元数据与服务端登记记录不一致，元数据曾被改动。"
	}
	insertVerifyLog(m.PhotoID, "", res.Verdict, res.Message)
	return res
}

// ============ 感知哈希（pHash）============

// phash 计算 64-bit 感知哈希（32x32 灰度 → DCT → 8x8 低频 → 均值二值化）
func phash(img image.Image) []byte {
	const N = 32
	g := gray32(img)
	// 归一化到 [-128, 127]
	for i := range g {
		for j := range g[i] {
			g[i][j] -= 128
		}
	}
	dct := dct2D(g)
	// 取 8x8 低频（含 DC），计算均值后比较
	var sum float64
	coeffs := [8][8]float64{}
	for u := 0; u < 8; u++ {
		for v := 0; v < 8; v++ {
			coeffs[u][v] = dct[u][v]
			sum += dct[u][v]
		}
	}
	mean := sum / 64.0
	var bits []byte
	var cur byte
	bitIdx := 0
	for u := 0; u < 8; u++ {
		for v := 0; v < 8; v++ {
			if coeffs[u][v] > mean {
				cur |= 1 << (7 - bitIdx%8)
			}
			bitIdx++
			if bitIdx%8 == 0 {
				bits = append(bits, cur)
				cur = 0
			}
		}
	}
	return bits
}

// gray32 缩放为 32x32 灰度
func gray32(img image.Image) [32][32]float64 {
	b := img.Bounds()
	var out [32][32]float64
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			srcX := b.Min.X + x*b.Dx()/32
			srcY := b.Min.Y + y*b.Dy()/32
			if srcX >= b.Max.X {
				srcX = b.Max.X - 1
			}
			if srcY >= b.Max.Y {
				srcY = b.Max.Y - 1
			}
			r, g, bb, _ := img.At(srcX, srcY).RGBA()
			out[y][x] = 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(bb>>8)
		}
	}
	return out
}

// dct2D 二维离散余弦变换（N=32）
func dct2D(f [32][32]float64) [32][32]float64 {
	const N = 32
	var F [32][32]float64
	for u := 0; u < N; u++ {
		for v := 0; v < N; v++ {
			var sum float64
			cu := alpha(u, N)
			cv := alpha(v, N)
			for x := 0; x < N; x++ {
				for y := 0; y < N; y++ {
					sum += f[x][y] *
						math.Cos((2*float64(x)+1)*float64(u)*math.Pi/(2*N)) *
						math.Cos((2*float64(y)+1)*float64(v)*math.Pi/(2*N))
				}
			}
			F[u][v] = cu * cv * sum
		}
	}
	return F
}

func alpha(n, N int) float64 {
	if n == 0 {
		return math.Sqrt(1.0 / float64(N))
	}
	return math.Sqrt(2.0 / float64(N))
}

func hammingDistance(a, b []byte) int {
	d := 0
	for i := range a {
		x := a[i] ^ b[i]
		for x != 0 {
			d++
			x &= x - 1
		}
	}
	return d
}

// imageBytes 将图片编码为字节流（用于哈希）
func imageBytes(img image.Image) []byte {
	// 为保证哈希稳定，统一编码为 PNG
	return pngEncode(img)
}
