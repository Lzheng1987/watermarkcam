package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strconv"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// WatermarkSettings 水印样式设置（前端 JSON 直接映射）
type WatermarkSettings struct {
	ShowDateTime bool   `json:"showDateTime"` // 显示日期时间
	ShowGPS      bool   `json:"showGPS"`      // 显示经纬度
	ShowLocation bool   `json:"showLocation"` // 显示地址文本
	CustomText   string `json:"customText"`   // 自定义文字（可为空）
	Position     string `json:"position"`     // left-bottom | right-bottom | left-top | right-top
	FontScale    int    `json:"fontScale"`    // 字号比例 10-100（相对于基准字号）
	TextColor    string `json:"textColor"`    // 文字颜色 #RRGGBB
	BarColor     string `json:"barColor"`     // 背景条颜色 #RRGGBBAA 或 #RRGGBB
	ShowBar      bool   `json:"showBar"`      // 是否显示背景条
	BorderRadius int    `json:"borderRadius"` // 圆角半径 px
}

// defaultSettings 返回默认水印设置
func defaultSettings() WatermarkSettings {
	return WatermarkSettings{
		ShowDateTime: true,
		ShowGPS:      true,
		ShowLocation: false,
		CustomText:   "",
		Position:     "left-bottom",
		FontScale:    25,
		TextColor:    "#FFFFFF",
		BarColor:     "#00000099",
		ShowBar:      true,
		BorderRadius: 10,
	}
}

func parseHexColor(s string) color.NRGBA {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 6 {
		s += "FF"
	}
	if len(s) != 8 {
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	return color.NRGBA{
		R: uint8(v >> 24 & 0xFF),
		G: uint8(v >> 16 & 0xFF),
		B: uint8(v >> 8 & 0xFF),
		A: uint8(v & 0xFF),
	}
}

// wmLine 水印的一行文本
type wmLine struct {
	text string
	size float64 // 该行字号（px）
}

// buildWatermarkLines 根据照片信息与设置组装水印文本行
func buildWatermarkLines(p Photo, s WatermarkSettings) []wmLine {
	lines := []wmLine{}
	if s.ShowDateTime {
		t := "2026-01-01 00:00:00"
		if p.ShotAt != "" {
			t = p.ShotAt
		}
		week := weekCN(p.ShotAt)
		lines = append(lines, wmLine{text: t + " " + week, size: 1.0})
	}
	if s.ShowGPS && (p.Latitude != 0 || p.Longitude != 0) {
		lines = append(lines, wmLine{text: formatGPS(p.Latitude, p.Longitude), size: 0.86})
	}
	if s.ShowLocation && p.LocationText != "" {
		lines = append(lines, wmLine{text: p.LocationText, size: 0.86})
	}
	// 自定义文字支持多行（\n 拆分）
	if s.CustomText != "" {
		for _, ln := range strings.Split(s.CustomText, "\n") {
			ln = strings.TrimSpace(ln)
			if ln != "" {
				lines = append(lines, wmLine{text: ln, size: 0.86})
			}
		}
	}
	return lines
}

func weekCN(ts string) string {
	if len(ts) < 10 {
		return ""
	}
	// 解析 "2006-01-02" 得到星期
	var y, m, d int
	if _, err := fmt.Sscanf(ts[:10], "%d-%d-%d", &y, &m, &d); err != nil {
		return ""
	}
	// 蔡勒公式或基于 1970-01-01(星期四) 计算
	days := dayOfYear(y, m, d)
	// 1970-01-01 是星期四(4)，(days-1+4) % 7
	wd := (days + 3) % 7
	names := []string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	if wd < 0 {
		wd += 7
	}
	return names[wd]
}

// dayOfYear 计算自 1970-01-01 起的天数（含当年之前的天数）
func dayOfYear(y, m, d int) int {
	days := 0
	for i := 1970; i < y; i++ {
		days += 365
		if isLeap(i) {
			days++
		}
	}
	mdays := []int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	if isLeap(y) {
		mdays[1] = 29
	}
	for i := 0; i < m-1; i++ {
		days += mdays[i]
	}
	return days + d - 1
}

func isLeap(y int) bool {
	return y%4 == 0 && (y%100 != 0 || y%400 == 0)
}

func formatGPS(lat, lng float64) string {
	ns := "N"
	ew := "E"
	if lat < 0 {
		ns = "S"
		lat = -lat
	}
	if lng < 0 {
		ew = "W"
		lng = -lng
	}
	return fmt.Sprintf("%s %.6f°  %s %.6f°", ns, lat, ew, lng)
}

// applyWatermark 在图片上绘制水印，返回新 RGBA 图（不修改原图）
func applyWatermark(src image.Image, p Photo, s WatermarkSettings) (*image.RGBA, error) {
	lines := buildWatermarkLines(p, s)
	if len(lines) == 0 {
		// 无水印内容：直接转换
		dst := image.NewRGBA(src.Bounds())
		draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
		return dst, nil
	}

	data, err := loadFont()
	if err != nil {
		return nil, err
	}
	otf, err := parseFont(data)
	if err != nil {
		return nil, err
	}

	b := src.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)

	// 基准字号：短边的 3.2%，再按用户比例缩放
	short := b.Dx()
	if b.Dy() < short {
		short = b.Dy()
	}
	scale := float64(s.FontScale) / 30.0
	baseSize := float64(short) * 0.032 * scale
	if baseSize < 10 {
		baseSize = 10
	}

	// 预渲染每行文本，获得宽度/高度
	type drawn struct {
		text  string
		w, h  int
		image *image.RGBA
	}
	var drawnLines []drawn
	padX := int(baseSize * 0.6)
	padY := int(baseSize * 0.45)
	gap := int(baseSize * 0.18)

	maxW := 0
	for _, ln := range lines {
		px := baseSize * ln.size
		face, err := newFace(otf, px)
		if err != nil {
			return nil, err
		}
		txtImg := image.NewRGBA(image.Rect(0, 0, 1, 1))
		textCol := parseHexColor(s.TextColor)
		dr := &font.Drawer{
			Dst:  txtImg,
			Src:  image.NewUniform(textCol),
			Face: face,
			Dot:  fixed.P(0, 0),
		}
		m := dr.MeasureString(ln.text)
		lineW := m.Ceil()
		// 高度：face 度量
		metrics := face.Metrics()
		lineH := (metrics.Ascent + metrics.Descent).Ceil()
		lineImg := image.NewRGBA(image.Rect(0, 0, lineW+4, lineH+4))
		dr.Dst = lineImg
		dr.Dot = fixed.P(2, 2+metrics.Ascent.Ceil())
		dr.DrawString(ln.text)
		drawnLines = append(drawnLines, drawn{text: ln.text, w: lineW, h: lineH, image: lineImg})
		if lineW > maxW {
			maxW = lineW
		}
	}

	barW := maxW + padX*2
	barH := padY*2 + gap*(len(drawnLines)-1)
	for _, dl := range drawnLines {
		barH += dl.h
	}

	// 背景条位置
	var barX, barY int
	margin := int(baseSize * 0.5)
	switch s.Position {
	case "right-bottom":
		barX = b.Dx() - barW - margin
		barY = b.Dy() - barH - margin
	case "left-top":
		barX = margin
		barY = margin
	case "right-top":
		barX = b.Dx() - barW - margin
		barY = margin
	default: // left-bottom
		barX = margin
		barY = b.Dy() - barH - margin
	}
	if barX < 0 {
		barX = 0
	}
	if barY < 0 {
		barY = 0
	}

	// 绘制圆角背景条
	if s.ShowBar {
		barCol := parseHexColor(s.BarColor)
		radius := s.BorderRadius
		if radius <= 0 {
			radius = 10
		}
		drawRoundRect(dst, image.Rect(barX, barY, barX+barW, barY+barH), barCol, radius)
	} else {
		// 无背景条时文字直接绘制，无阴影
	}

	// 绘制文本
	ty := barY + padY
	for _, dl := range drawnLines {
		txtX := barX + padX
		draw.Draw(dst, image.Rect(txtX, ty, txtX+dl.image.Bounds().Dx(), ty+dl.image.Bounds().Dy()),
			dl.image, dl.image.Bounds().Min, draw.Over)
		ty += dl.h + gap
	}

	return dst, nil
}

// drawRoundRect 绘制带透明度的圆角矩形
func drawRoundRect(dst draw.Image, r image.Rectangle, col color.NRGBA, radius int) {
	if radius > r.Dx()/2 {
		radius = r.Dx() / 2
	}
	if radius > r.Dy()/2 {
		radius = r.Dy() / 2
	}
	src := image.NewUniform(col)
	// 主体
	draw.Draw(dst, image.Rect(r.Min.X+radius, r.Min.Y, r.Max.X-radius, r.Max.Y), src, image.Point{}, draw.Over)
	draw.Draw(dst, image.Rect(r.Min.X, r.Min.Y+radius, r.Max.X, r.Max.Y-radius), src, image.Point{}, draw.Over)
	// 四个圆角：逐像素判断
	for dy := 0; dy < radius; dy++ {
		for dx := 0; dx < radius; dx++ {
			// 圆心在 (min+radius, min+radius)，判断 (dx+0.5, dy+0.5) 是否在圆内
			cx := float64(dx) + 0.5 - float64(radius)
			cy := float64(dy) + 0.5 - float64(radius)
			if cx*cx+cy*cy <= float64(radius*radius) {
				dst.Set(r.Min.X+dx, r.Min.Y+dy, col)
				dst.Set(r.Max.X-1-dx, r.Min.Y+dy, col)
				dst.Set(r.Min.X+dx, r.Max.Y-1-dy, col)
				dst.Set(r.Max.X-1-dx, r.Max.Y-1-dy, col)
			}
		}
	}
}
