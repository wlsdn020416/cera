// appicon은 앱 상단의 픽셀 꿀벌(app/frontend/src/sprites.ts)로 앱 아이콘과 README 배너를 그린다.
//
//	go run ./internal/tools/appicon   # app/build/appicon.png, app/build/windows/icon.ico, docs/banner.gif, app/frontend/src/assets/{hero,honeycomb}*
//
// macOS의 icns는 wails build가 appicon.png로 만든다.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

var bee = []string{
	"...www..www.....",
	"..wpppwwpppw....",
	"..wpppwwpppw.y.y",
	"...wppwwppw..o.o",
	"....ooooooo.ooo.",
	"...oyykkyykkwyyo",
	"..oyyykkyykkyyyy",
	"ooyyyykkyykkyyky",
	"..oyyykkyykkyyky",
	"...oookkookkyyyo",
	"....ooooooooooo.",
	".....k....k.....",
}

var palette = map[byte]color.NRGBA{
	'k': {0x16, 0x13, 0x0f, 255}, 'w': {0xff, 0xf6, 0xe0, 255}, 'o': {0xad, 0x65, 0x18, 255},
	'p': {0xf3, 0xd9, 0xa0, 255}, 'y': {0xf5, 0xa6, 0x23, 255},
}

// draw는 한 변이 size인 아이콘이다. hive이면 둥근 사각형과 벌집 칸을 깐다. margin은 둘레 여백, cell은 꿀벌 도트 한 칸(모두 픽셀).
func draw(size, margin, cell int, hive bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	mid, half := float64(size)/2, float64(size-2*margin)/2
	radius := half * 0.45
	for y := range size {
		for x := range size {
			// 둥근 사각형까지의 거리로 가장자리를 부드럽게 한다.
			dx := math.Max(math.Abs(float64(x)+.5-mid)-half+radius, 0)
			dy := math.Max(math.Abs(float64(y)+.5-mid)-half+radius, 0)
			a := min(max(radius-math.Hypot(dx, dy)+.5, 0), 1)
			if a == 0 || !hive {
				continue
			}
			c := cellColor(float64(x)-mid, float64(y)-mid, half, float64(cell)/2)
			c.A = uint8(a*255 + .5)
			img.SetNRGBA(x, y, c)
		}
	}
	left, top := (size-16*cell)/2, (size-len(bee)*cell)/2
	for r, line := range bee {
		for c := range len(line) {
			p, ok := palette[line[c]]
			if !ok {
				continue
			}
			for y := range cell {
				for x := range cell {
					img.SetNRGBA(left+c*cell+x, top+r*cell+y, p)
				}
			}
		}
	}
	return img
}

// cellColor는 꿀벌 뒤의 벌집 칸(도트로 끊은 육각형)이다.
func cellColor(x, y, half, dot float64) color.NRGBA {
	x, y = math.Abs((math.Floor(x/dot)+.5)*dot), math.Abs((math.Floor(y/dot)+.5)*dot)
	r := math.Max(x, x/2+y*math.Sqrt(3)/2) / half // 위아래가 뾰족한 육각형
	switch {
	case r < .76:
		return color.NRGBA{0x4a, 0x33, 0x14, 255}
	case r < .83:
		return color.NRGBA{0xc9, 0x7d, 0x1a, 255}
	}
	return color.NRGBA{0x24, 0x1e, 0x16, 255}
}

func encode(img image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

// ico는 PNG를 그대로 담는 형식이다(Windows Vista 이상).
func ico(images []*image.NRGBA) []byte {
	var head, body bytes.Buffer
	put := func(v ...any) {
		for _, x := range v {
			_ = binary.Write(&head, binary.LittleEndian, x)
		}
	}
	put(uint16(0), uint16(1), uint16(len(images)))
	for _, img := range images {
		data, n := encode(img), img.Bounds().Dx()
		put(uint8(n), uint8(n), uint16(0), uint16(1), uint16(32), uint32(len(data)), uint32(6+16*len(images)+body.Len())) // 256은 0으로 적는다
		body.Write(data)
	}
	return append(head.Bytes(), body.Bytes()...)
}

func main() {
	out := filepath.Join("app", "build")
	// 작은 크기는 배경 없이 꿀벌만, 도트가 뭉개지지 않는 정수 배율로 꽉 채운다.
	files := map[string][]byte{
		filepath.Join(out, "appicon.png"): encode(draw(1024, 100, 32, true)),
		filepath.Join(out, "windows", "icon.ico"): ico([]*image.NRGBA{
			draw(256, 4, 10, true), draw(128, 2, 5, true), draw(64, 0, 4, false),
			draw(48, 0, 3, false), draw(32, 0, 2, false), draw(16, 0, 1, false),
		}),
	}
	assets := filepath.Join("app", "frontend", "src", "assets")
	files[filepath.Join("docs", "banner.gif")], _ = banner(false)
	moving, still := banner(true)
	files[filepath.Join(assets, "hero.gif")] = moving
	files[filepath.Join(assets, "hero-still.png")] = still // 움직임을 줄인 화면용
	files[filepath.Join(assets, "honeycomb.png")] = honeycomb()
	for path, data := range files {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}
