package imgcodec

import (
	"image"
	"math"
)

// FitDimensions computes aspect-ratio-preserving target dimensions bounded by maxW x maxH
// without upscaling images that already fit.
func FitDimensions(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 0, 0
	}
	if maxW <= 0 {
		maxW = srcW
	}
	if maxH <= 0 {
		maxH = srcH
	}
	if srcW <= maxW && srcH <= maxH {
		return srcW, srcH
	}
	scaleW := float64(maxW) / float64(srcW)
	scaleH := float64(maxH) / float64(srcH)
	scale := scaleW
	if scaleH < scale {
		scale = scaleH
	}
	tw := int(math.Round(float64(srcW) * scale))
	th := int(math.Round(float64(srcH) * scale))
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	return tw, th
}

// ResizeFit scales src proportionally to fit within maxW x maxH.
// Uses area averaging (box filter) for crisp downscaling and bilinear filtering otherwise.
func ResizeFit(src *image.NRGBA, maxW, maxH int) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	dstW, dstH := FitDimensions(srcW, srcH, maxW, maxH)
	if dstW <= 0 || dstH <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}
	if dstW == srcW && dstH == srcH {
		cp := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		for y := 0; y < srcH; y++ {
			copy(cp.Pix[y*cp.Stride:y*cp.Stride+srcW*4], src.Pix[y*src.Stride:y*src.Stride+srcW*4])
		}
		return cp
	}
	if srcW >= dstW*2 || srcH >= dstH*2 {
		return resizeArea(src, dstW, dstH)
	}
	return resizeBilinear(src, dstW, dstH)
}

func resizeArea(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		sy0 := int(math.Floor(float64(dy) * scaleY))
		sy1 := int(math.Ceil(float64(dy+1) * scaleY))
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > srcH {
			sy1 = srcH
		}
		for dx := 0; dx < dstW; dx++ {
			sx0 := int(math.Floor(float64(dx) * scaleX))
			sx1 := int(math.Ceil(float64(dx+1) * scaleX))
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > srcW {
				sx1 = srcW
			}

			var sumR, sumG, sumB, sumA uint64
			var count uint64
			for sy := sy0; sy < sy1; sy++ {
				rowOff := sy * src.Stride
				for sx := sx0; sx < sx1; sx++ {
					i := rowOff + sx*4
					a := uint64(src.Pix[i+3])
					sumR += uint64(src.Pix[i]) * a
					sumG += uint64(src.Pix[i+1]) * a
					sumB += uint64(src.Pix[i+2]) * a
					sumA += a
					count++
				}
			}

			di := dy*dst.Stride + dx*4
			if count == 0 || sumA == 0 {
				dst.Pix[di] = 0
				dst.Pix[di+1] = 0
				dst.Pix[di+2] = 0
				dst.Pix[di+3] = 0
			} else {
				dst.Pix[di] = clampU8((sumR + sumA/2) / sumA)
				dst.Pix[di+1] = clampU8((sumG + sumA/2) / sumA)
				dst.Pix[di+2] = clampU8((sumB + sumA/2) / sumA)
				dst.Pix[di+3] = clampU8((sumA + count/2) / count)
			}
		}
	}
	return dst
}

func resizeBilinear(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		fy := (float64(dy)+0.5)*scaleY - 0.5
		if fy < 0 {
			fy = 0
		}
		y0 := int(math.Floor(fy))
		y1 := y0 + 1
		wy := fy - float64(y0)
		if y0 >= srcH {
			y0 = srcH - 1
		}
		if y1 >= srcH {
			y1 = srcH - 1
		}

		for dx := 0; dx < dstW; dx++ {
			fx := (float64(dx)+0.5)*scaleX - 0.5
			if fx < 0 {
				fx = 0
			}
			x0 := int(math.Floor(fx))
			x1 := x0 + 1
			wx := fx - float64(x0)
			if x0 >= srcW {
				x0 = srcW - 1
			}
			if x1 >= srcW {
				x1 = srcW - 1
			}

			i00 := y0*src.Stride + x0*4
			i10 := y0*src.Stride + x1*4
			i01 := y1*src.Stride + x0*4
			i11 := y1*src.Stride + x1*4

			w00 := (1 - wx) * (1 - wy)
			w10 := wx * (1 - wy)
			w01 := (1 - wx) * wy
			w11 := wx * wy

			di := dy*dst.Stride + dx*4
			for c := 0; c < 4; c++ {
				v := float64(src.Pix[i00+c])*w00 +
					float64(src.Pix[i10+c])*w10 +
					float64(src.Pix[i01+c])*w01 +
					float64(src.Pix[i11+c])*w11
				dst.Pix[di+c] = uint8(math.Round(v))
			}
		}
	}
	return dst
}

func clampU8(v uint64) uint8 {
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// MakeThumbnailPNG resizes src to fit maxW x maxH and encodes the result as PNG.
func MakeThumbnailPNG(src *image.NRGBA, maxW, maxH int) ([]byte, int, int, error) {
	thumb := ResizeFit(src, maxW, maxH)
	data, err := EncodePNG(thumb)
	if err != nil {
		return nil, 0, 0, err
	}
	b := thumb.Bounds()
	return data, b.Dx(), b.Dy(), nil
}

// CompositeBGRA32BottomUp produces a bottom-up 32-bit BGRA pixel buffer suitable for
// Win32 GDI StretchDIBits, alpha-blending translucent pixels over (bgR, bgG, bgB).
func CompositeBGRA32BottomUp(src *image.NRGBA, bgR, bgG, bgB uint8) []byte {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]byte, w*h*4)
	for row := 0; row < h; row++ {
		srcY := h - 1 - row
		srcRow := src.Pix[srcY*src.Stride : srcY*src.Stride+w*4]
		dstRow := out[row*w*4 : (row+1)*w*4]
		for x := 0; x < w; x++ {
			i := x * 4
			r, g, bl, a := uint32(srcRow[i]), uint32(srcRow[i+1]), uint32(srcRow[i+2]), uint32(srcRow[i+3])
			if a == 255 {
				dstRow[i] = uint8(bl)
				dstRow[i+1] = uint8(g)
				dstRow[i+2] = uint8(r)
				dstRow[i+3] = 255
			} else if a == 0 {
				dstRow[i] = bgB
				dstRow[i+1] = bgG
				dstRow[i+2] = bgR
				dstRow[i+3] = 255
			} else {
				inv := 255 - a
				dstRow[i] = uint8((bl*a + uint32(bgB)*inv + 127) / 255)
				dstRow[i+1] = uint8((g*a + uint32(bgG)*inv + 127) / 255)
				dstRow[i+2] = uint8((r*a + uint32(bgR)*inv + 127) / 255)
				dstRow[i+3] = 255
			}
		}
	}
	return out
}
