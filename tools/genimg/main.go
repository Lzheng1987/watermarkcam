// 测试图片生成器：生成原图与篡改图
package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
)

func main() {
	// 800x600 渐变测试图（模拟风景照片）
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			img.Set(x, y, color.NRGBA{
				R: uint8(120 + x/8),
				G: uint8(100 + y/8),
				B: uint8(160 + (x+y)/12),
				A: 255,
			})
		}
	}
	// 画几个"景物"色块
	draw.Draw(img, image.Rect(100, 100, 400, 350), &image.Uniform{color.NRGBA{80, 140, 90, 255}}, image.Point{}, draw.Over)
	draw.Draw(img, image.Rect(500, 200, 720, 500), &image.Uniform{color.NRGBA{70, 90, 150, 255}}, image.Point{}, draw.Over)

	saveJPEG("test_orig.jpg", img)

	// 篡改图：左半边涂黑 + 右下角加文字块
	tam := image.NewRGBA(img.Bounds())
	draw.Draw(tam, tam.Bounds(), img, image.Point{}, draw.Src)
	draw.Draw(tam, image.Rect(0, 0, 400, 600), &image.Uniform{color.NRGBA{0, 0, 0, 255}}, image.Point{}, draw.Over)
	draw.Draw(tam, image.Rect(600, 480, 780, 560), &image.Uniform{color.NRGBA{255, 200, 0, 255}}, image.Point{}, draw.Over)
	saveJPEG("test_tampered.jpg", tam)
}

func saveJPEG(name string, img image.Image) {
	f, _ := os.Create(name)
	defer f.Close()
	_ = jpeg.Encode(f, img, &jpeg.Options{Quality: 92})
}
