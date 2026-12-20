package desk

import (
	"crypto/rand"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math/big"
)

// Five pixels per row. The PNG contains no text or answer metadata.
var digits = [10][7]byte{
	{14, 17, 17, 17, 17, 17, 14},
	{4, 12, 4, 4, 4, 4, 14},
	{14, 17, 1, 2, 4, 8, 31},
	{30, 1, 1, 14, 1, 1, 30},
	{2, 6, 10, 18, 31, 2, 2},
	{31, 16, 16, 30, 1, 1, 30},
	{14, 16, 16, 30, 17, 17, 14},
	{31, 1, 2, 4, 8, 8, 8},
	{14, 17, 17, 14, 17, 17, 14},
	{14, 17, 17, 15, 1, 1, 14},
}

func captchaCode() string {
	var code [4]byte
	for i := range code {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			panic(err)
		}
		code[i] = '0' + byte(n.Int64())
	}
	return string(code[:])
}

func writeCaptcha(w io.Writer, code string) {
	img := image.NewRGBA(image.Rect(0, 0, 132, 44))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{226, 242, 246, 255}), image.Point{}, draw.Src)
	var noise [320]byte
	rand.Read(noise[:])
	for i := 8; i < len(noise); i += 2 {
		img.SetRGBA(int(noise[i])%132, int(noise[i+1])%44, color.RGBA{130, 187, 202, 255})
	}
	for i, digit := range code {
		ink := image.NewUniform(color.RGBA{20, 60 + noise[i]%55, 110 + noise[i+4]%50, 255})
		for row, mask := range digits[digit-'0'] {
			y := 4 + int(noise[i]%9) + row*4
			for col := 0; col < 5; col++ {
				if mask&(16>>col) != 0 {
					x := 9 + i*31 + col*4 + (3-row)*(int(noise[i+4]%3)-1)
					draw.Draw(img, image.Rect(x, y, x+4, y+4), ink, image.Point{}, draw.Src)
				}
			}
		}
	}
	_ = png.Encode(w, img)
}
