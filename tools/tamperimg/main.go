// 测试篡改工具：基于已生成的水印图生成不同场景的验证图
package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		println("usage: tamperimg <watermark.png>")
		os.Exit(1)
	}
	in := os.Args[1]

	f, err := os.Open(in)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		panic(err)
	}

	b := src.Bounds()

	// 1. 模拟转码：PNG → JPEG（破坏 LSB，隐写丢失）
	jf, _ := os.Create("wm_reencoded.jpg")
	defer jf.Close()
	_ = jpeg.Encode(jf, src, &jpeg.Options{Quality: 85})

	// 2. 修改一像素（破坏 sha256 校验，corrupt）
	tam := image.NewRGBA(b)
	draw.Draw(tam, b, src, b.Min, draw.Src)
	c := tam.RGBAAt(100, 100)
	c.R += 30
	tam.SetRGBA(100, 100, c)
	pf, _ := os.Create("wm_corrupt.png")
	defer pf.Close()
	_ = png.Encode(pf, tam)

	// 3. 内容大改（左半黑），pHash 相似度会很低
	big := image.NewRGBA(b)
	draw.Draw(big, b, src, b.Min, draw.Src)
	draw.Draw(big, image.Rect(0, 0, b.Dx()/2, b.Dy()), &image.Uniform{color.NRGBA{0, 0, 0, 255}}, image.Point{}, draw.Src)
	pf2, _ := os.Create("wm_heavyedit.png")
	defer pf2.Close()
	_ = png.Encode(pf2, big)

	println("生成: wm_reencoded.jpg / wm_corrupt.png / wm_heavyedit.png")
}
