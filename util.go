package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
)

// pngEncode 将图片编码为 PNG 字节流（无损，隐写信息可保留）
func pngEncode(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

// jpegEncode 将图片编码为 JPEG 字节流（用于缩略图）
func jpegEncode(img image.Image, quality int) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil
	}
	return buf.Bytes()
}

// makeThumb 生成缩略图（最长边 maxSide，JPEG）
func makeThumb(img image.Image, maxSide int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxSide && h <= maxSide {
		dst := image.NewRGBA(b)
		copy(dst.Pix, toRGBAPix(img, b))
		return dst
	}
	scale := float64(maxSide) / float64(max(w, h))
	nw := int(float64(w) * scale)
	nh := int(float64(h) * scale)
	return resize(img, nw, nh)
}

// toRGBAPix 把任意图片像素拷入 RGBA pix 切片（保持不透明）
func toRGBAPix(img image.Image, b image.Rectangle) []byte {
	pix := make([]byte, b.Dx()*b.Dy()*4)
	i := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bb, a := img.At(x, y).RGBA()
			pix[i] = byte(r >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(bb >> 8)
			pix[i+3] = byte(a >> 8)
			i += 4
		}
	}
	return pix
}

// resize 最近邻缩放（简单且快，缩略图足够）
func resize(img image.Image, nw, nh int) *image.RGBA {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			sx := b.Min.X + x*b.Dx()/nw
			sy := b.Min.Y + y*b.Dy()/nh
			if sx >= b.Max.X {
				sx = b.Max.X - 1
			}
			if sy >= b.Max.Y {
				sy = b.Max.Y - 1
			}
			r, g, bb, a := img.At(sx, sy).RGBA()
			off := (y*nw + x) * 4
			dst.Pix[off] = byte(r >> 8)
			dst.Pix[off+1] = byte(g >> 8)
			dst.Pix[off+2] = byte(bb >> 8)
			dst.Pix[off+3] = byte(a >> 8)
		}
	}
	return dst
}
