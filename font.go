package main

import (
	"fmt"
	"os"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// fontCandidates 是跨平台的中文字体候选路径，按优先级排列
var fontCandidates = []string{
	// Windows
	`C:\Windows\Fonts\msyh.ttc`,    // 微软雅黑
	`C:\Windows\Fonts\msyhbd.ttc`,  // 微软雅黑粗体
	`C:\Windows\Fonts\simhei.ttf`,  // 黑体
	`C:\Windows\Fonts\simsun.ttc`,  // 宋体
	`C:\Windows\Fonts\Deng.ttf`,    // 等线
	`C:\Windows\Fonts\arial.ttf`,   // Arial
	// macOS
	`/System/Library/Fonts/PingFang.ttc`,
	`/System/Library/Fonts/STHeiti Medium.ttc`,
	`/System/Library/Fonts/Hiragino Sans GB.ttc`,
	`/System/Library/Fonts/Helvetica.ttc`,
	// Linux
	`/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc`,
	`/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc`,
	`/usr/share/fonts/truetype/wqy/wqy-microhei.ttc`,
	`/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc`,
	`/usr/share/fonts/truetype/arphic/uming.ttc`,
	`/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf`,
}

var (
	fontOnce  sync.Once
	fontPath  string
	fontData  []byte
	fontError error
)

// loadFont 探测并加载系统字体（支持 ttf / ttc / otf）
func loadFont() ([]byte, error) {
	fontOnce.Do(func() {
		for _, p := range fontCandidates {
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			// 校验可解析
			if _, err := opentype.Parse(data); err != nil {
				if _, err2 := opentype.ParseCollection(data); err2 != nil {
					continue
				}
			}
			fontPath, fontData = p, data
			return
		}
		fontError = fmt.Errorf("未找到可用的中文字体文件，请安装微软雅黑/黑体/思源黑体等字体")
	})
	return fontData, fontError
}

// parseFont 解析字体数据，返回 opentype.Font（自动处理 ttf/ttc/otf）
func parseFont(data []byte) (*opentype.Font, error) {
	if f, err := opentype.Parse(data); err == nil {
		return f, nil
	}
	if c, err := opentype.ParseCollection(data); err == nil {
		// 取字体集第一个（一般即常规体）
		return c.Font(0)
	}
	return nil, fmt.Errorf("字体解析失败")
}

// newFace 按指定像素大小创建字体 face
func newFace(f *opentype.Font, px float64) (font.Face, error) {
	return opentype.NewFace(f, &opentype.FaceOptions{
		Size:    px,
		DPI:     72,
		Hinting: font.HintingFull,
	})
}
