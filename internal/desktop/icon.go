package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"runtime"
	"sync"
)

var (
	iconsOnce      sync.Once
	appIconPNG     []byte
	trayColorPNG   []byte
	trayMonoPNG    []byte
	thumbPrevPNG   []byte
	thumbPlayPNG   []byte
	thumbPausePNG  []byte
	thumbNextPNG   []byte
)

func initIcons() {
	iconsOnce.Do(func() {
		appIconPNG = renderAppIconPNG(64)
		trayColorPNG = renderAppIconPNG(32)
		trayMonoPNG = renderTrayTemplatePNG(36)
		thumbPrevPNG = renderThumbIconPNG(24, "prev")
		thumbPlayPNG = renderThumbIconPNG(24, "play")
		thumbPausePNG = renderThumbIconPNG(24, "pause")
		thumbNextPNG = renderThumbIconPNG(24, "next")
	})
}

// AppIconPNG returns an embedded 64x64 crisp XMusic app icon as PNG bytes.
func AppIconPNG() []byte {
	initIcons()
	return appIconPNG
}

// TrayIconPNG returns the system tray PNG icon and whether it is a monochrome template icon.
func TrayIconPNG() (pngBytes []byte, isTemplate bool) {
	initIcons()
	if runtime.GOOS == "darwin" {
		return trayMonoPNG, true
	}
	return trayColorPNG, false
}

// ThumbPrevIconPNG returns a 24x24 white Previous icon PNG for Windows taskbar thumbbar.
func ThumbPrevIconPNG() []byte {
	initIcons()
	return thumbPrevPNG
}

// ThumbPlayIconPNG returns a 24x24 white Play icon PNG for Windows taskbar thumbbar.
func ThumbPlayIconPNG() []byte {
	initIcons()
	return thumbPlayPNG
}

// ThumbPauseIconPNG returns a 24x24 white Pause icon PNG for Windows taskbar thumbbar.
func ThumbPauseIconPNG() []byte {
	initIcons()
	return thumbPausePNG
}

// ThumbNextIconPNG returns a 24x24 white Next icon PNG for Windows taskbar thumbbar.
func ThumbNextIconPNG() []byte {
	initIcons()
	return thumbNextPNG
}

func encodePNG(img image.Image) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// roundedRectSDF returns signed distance (<=0 inside) for a rounded box centered at (cx, cy).
func roundedRectSDF(x, y, cx, cy, halfW, halfH, r float64) float64 {
	dx := math.Abs(x-cx) - (halfW - r)
	dy := math.Abs(y-cy) - (halfH - r)
	outside := math.Hypot(math.Max(dx, 0), math.Max(dy, 0))
	inside := math.Min(math.Max(dx, dy), 0)
	return outside + inside - r
}

func distPointToSegment(px, py, ax, ay, bx, by float64) float64 {
	vx, vy := bx-ax, by-ay
	wx, wy := px-ax, py-ay
	lenSq := vx*vx + vy*vy
	if lenSq <= 1e-9 {
		return math.Hypot(px-ax, py-ay)
	}
	t := (wx*vx + wy*vy) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(ax+t*vx), py-(ay+t*vy))
}

// musicNoteAlpha returns anti-aliased alpha [0,1] for a clean dual-stem musical note in normalized [0,1] coords.
func musicNoteAlpha(nx, ny float64) float64 {
	// Left & right noteheads (tilted subtle ellipses approximated by circles).
	dHead1 := math.Hypot((nx-0.34)/0.115, (ny-0.68)/0.095) - 1.0
	dHead2 := math.Hypot((nx-0.66)/0.115, (ny-0.61)/0.095) - 1.0

	// Stems & angled top beam.
	dStem1 := distPointToSegment(nx, ny, 0.425, 0.66, 0.425, 0.30) - 0.042
	dStem2 := distPointToSegment(nx, ny, 0.745, 0.59, 0.745, 0.23) - 0.042
	dBeam := distPointToSegment(nx, ny, 0.425, 0.30, 0.745, 0.23) - 0.055

	d := math.Min(dHead1*0.095, dHead2*0.095)
	d = math.Min(d, dStem1)
	d = math.Min(d, dStem2)
	d = math.Min(d, dBeam)

	const edge = 0.024
	if d <= -edge {
		return 1
	}
	if d >= edge {
		return 0
	}
	return 0.5 - d/(2*edge)
}

func renderAppIconPNG(size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fSize := float64(size)
	cx, cy := fSize/2, fSize/2
	half := fSize * 0.45
	rad := fSize * 0.24

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			// 2x2 supersampling for crisp anti-aliased edges.
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					px := float64(x) + (float64(sx)+0.5)*0.5
					py := float64(y) + (float64(sy)+0.5)*0.5
					nx := px / fSize
					ny := py / fSize

					sdf := roundedRectSDF(px, py, cx, cy, half, half, rad)
					bgA := clamp01(0.5 - sdf/1.2)
					if bgA <= 0 {
						continue
					}

					// Rose-crimson (#F43F5E) to magenta-coral (#E11D48 -> #FB7185) diagonal gradient.
					t := clamp01(0.15 + 0.75*(nx*0.65+ny*0.55))
					bgR := lerp(251, 225, t)
					bgG := lerp(113, 29, t)
					bgB := lerp(133, 72, t)

					// Subtle top specular highlight.
					gloss := clamp01(1.0 - ny*2.2) * 0.16
					bgR = math.Min(255, bgR+gloss*255)
					bgG = math.Min(255, bgG+gloss*255)
					bgB = math.Min(255, bgB+gloss*255)

					// White musical note foreground.
					fgA := musicNoteAlpha(nx, ny)
					outR := bgR*(1-fgA) + 255*fgA
					outG := bgG*(1-fgA) + 255*fgA
					outB := bgB*(1-fgA) + 255*fgA

					rSum += outR * bgA
					gSum += outG * bgA
					bSum += outB * bgA
					aSum += bgA
				}
			}
			aAvg := aSum / 4.0
			if aAvg <= 0.001 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(clampByte(rSum / aSum)),
				G: uint8(clampByte(gSum / aSum)),
				B: uint8(clampByte(bSum / aSum)),
				A: uint8(clampByte(aAvg * 255)),
			})
		}
	}
	return encodePNG(img)
}

func renderTrayTemplatePNG(size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fSize := float64(size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var aSum float64
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					nx := (float64(x) + (float64(sx)+0.5)*0.5) / fSize
					ny := (float64(y) + (float64(sy)+0.5)*0.5) / fSize
					// Slightly enlarged note for macOS template menu bar legibility.
					sxN := (nx-0.5)/1.12 + 0.5
					syN := (ny-0.5)/1.12 + 0.5
					aSum += musicNoteAlpha(sxN, syN)
				}
			}
			a := aSum / 4.0
			if a <= 0.01 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: 0,
				G: 0,
				B: 0,
				A: uint8(clampByte(a * 255)),
			})
		}
	}
	return encodePNG(img)
}

func pointInTriangle(px, py, ax, ay, bx, by, cx, cy float64) bool {
	s1 := (px-bx)*(ay-by) - (ax-bx)*(py-by)
	s2 := (px-cx)*(by-cy) - (bx-cx)*(py-cy)
	s3 := (px-ax)*(cy-ay) - (cx-ax)*(py-ay)
	hasNeg := s1 < 0 || s2 < 0 || s3 < 0
	hasPos := s1 > 0 || s2 > 0 || s3 > 0
	return !(hasNeg && hasPos)
}

func renderThumbIconPNG(size int, kind string) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fSize := float64(size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var hits float64
			const sub = 3
			for sy := 0; sy < sub; sy++ {
				for sx := 0; sx < sub; sx++ {
					nx := (float64(x) + (float64(sx)+0.5)/sub) / fSize
					ny := (float64(y) + (float64(sy)+0.5)/sub) / fSize
					inside := false
					switch kind {
					case "play":
						inside = pointInTriangle(nx, ny, 0.30, 0.18, 0.30, 0.82, 0.80, 0.50)
					case "pause":
						inside = (nx >= 0.26 && nx <= 0.43 && ny >= 0.20 && ny <= 0.80) ||
							(nx >= 0.57 && nx <= 0.74 && ny >= 0.20 && ny <= 0.80)
					case "prev":
						inside = (nx >= 0.20 && nx <= 0.31 && ny >= 0.22 && ny <= 0.78) ||
							pointInTriangle(nx, ny, 0.78, 0.22, 0.78, 0.78, 0.34, 0.50)
					case "next":
						inside = (nx >= 0.69 && nx <= 0.80 && ny >= 0.22 && ny <= 0.78) ||
							pointInTriangle(nx, ny, 0.22, 0.22, 0.22, 0.78, 0.66, 0.50)
					}
					if inside {
						hits++
					}
				}
			}
			a := hits / float64(sub*sub)
			if a <= 0.01 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: 255,
				G: 255,
				B: 255,
				A: uint8(clampByte(a * 255)),
			})
		}
	}
	return encodePNG(img)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func clampByte(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return math.Round(v)
}
