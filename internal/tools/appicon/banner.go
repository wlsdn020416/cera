package main

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"log"
	"math"
)

// README 배너(docs/banner.gif)의 크기. 도트 한 칸을 bannerDot 픽셀로 키운다.
const (
	bannerW, bannerH, bannerDot = 240, 60, 4
	bannerFrames                = 12
)

var bannerColors = color.Palette{
	color.NRGBA{0x24, 0x1e, 0x16, 255}, // 바탕
	color.NRGBA{0x3a, 0x2b, 0x16, 255}, // 벌집 선
	color.NRGBA{0x4a, 0x33, 0x14, 255}, // 꿀이 찬 칸
	palette['k'], palette['w'], palette['o'], palette['p'], palette['y'],
}

var letters = [][]string{
	{".###.", "#...#", "#....", "#....", "#....", "#...#", ".###."},
	{"#####", "#....", "#....", "####.", "#....", "#....", "#####"},
	{"####.", "#...#", "#...#", "####.", "#.#..", "#..#.", "#...#"},
	{".###.", "#...#", "#...#", "#####", "#...#", "#...#", "#...#"},
}

// comb은 도트 (x, y)의 벌집 바탕색이다. 가장 가까운 두 칸의 중심까지 거리가 비슷하면 칸 사이의 선이다.
func comb(x, y int) color.NRGBA {
	const r = 9.0
	near, next, id := math.Inf(1), math.Inf(1), 0
	for row := range 7 {
		for col := range 18 {
			cx, cy := (float64(col)+float64(row%2)/2)*r*math.Sqrt(3), float64(row)*r*1.5
			d := math.Hypot(float64(x)-cx, float64(y)-cy)
			if d < near {
				near, next, id = d, near, row*31+col*17
			} else if d < next {
				next = d
			}
		}
	}
	switch {
	case next-near < 1.2:
		return bannerColors[1].(color.NRGBA)
	case id%7 == 0:
		return bannerColors[2].(color.NRGBA)
	}
	return bannerColors[0].(color.NRGBA)
}

// banner는 CERA 글자 양옆에서 꿀벌들이 날갯짓하는 반복 GIF와 그 첫 장면(PNG)이다.
func banner() (moving, still []byte) {
	out := gif.GIF{}
	for f := range bannerFrames {
		img := image.NewPaletted(image.Rect(0, 0, bannerW*bannerDot, bannerH*bannerDot), bannerColors)
		dot := func(x, y int, c color.Color) {
			i := uint8(bannerColors.Index(c))
			for dy := range bannerDot {
				for dx := range bannerDot {
					img.SetColorIndex(x*bannerDot+dx, y*bannerDot+dy, i)
				}
			}
		}
		for y := range bannerH {
			for x := range bannerW {
				dot(x, y, comb(x, y))
			}
		}
		const unit = 4
		left, top := (bannerW-(4*5+3)*unit)/2, (bannerH-7*unit)/2
		for _, layer := range []struct {
			off int
			c   color.Color
		}{{1, palette['o']}, {0, palette['y']}} {
			for i, letter := range letters {
				for r, line := range letter {
					for c, ch := range line {
						if ch != '#' {
							continue
						}
						for y := range unit {
							for x := range unit {
								dot(left+(i*6+c)*unit+x+layer.off, top+r*unit+y+layer.off, layer.c)
							}
						}
					}
				}
			}
		}
		for i, at := range []image.Point{{14, 14}, {42, 32}, {182, 12}, {210, 31}} {
			bob := int(math.Round(2 * math.Sin(2*math.Pi*(float64(f)/bannerFrames+float64(i)*.3))))
			for r, line := range bee {
				if r == 0 && (f+i)%2 == 1 { // 날개 끝을 접었다 편다
					continue
				}
				for c := range len(line) {
					if p, ok := palette[line[c]]; ok {
						dot(at.X+c, at.Y+r+bob, p)
					}
				}
			}
		}
		out.Image, out.Delay = append(out.Image, img), append(out.Delay, 9)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &out); err != nil {
		log.Fatal(err)
	}
	var first bytes.Buffer
	if err := png.Encode(&first, out.Image[0]); err != nil {
		log.Fatal(err)
	}
	return b.Bytes(), first.Bytes()
}
