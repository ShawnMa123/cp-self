package imgcodec

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math/bits"
)

const (
	biRGB            uint32 = 0
	biBitFields      uint32 = 3
	biAlphaBitFields uint32 = 6

	maxImageDim    = 32768
	maxImagePixels = 100_000_000
)

// ToNRGBA converts any image.Image into a tightly packed *image.NRGBA with origin (0,0).
func ToNRGBA(src image.Image) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if nrgba, ok := src.(*image.NRGBA); ok && b.Min.X == 0 && b.Min.Y == 0 && nrgba.Stride == w*4 {
		return nrgba
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// DecodePNG decodes PNG bytes into an *image.NRGBA.
func DecodePNG(data []byte) (*image.NRGBA, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode png: %w", err)
	}
	return ToNRGBA(img), nil
}

// EncodePNG encodes an image into PNG bytes with default compression.
func EncodePNG(img image.Image) ([]byte, error) {
	if img == nil {
		return nil, errors.New("nil image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// PixelHash computes a deterministic SHA-256 digest of dimensions and NRGBA pixels
// so identical images captured via CF_DIB, CF_DIBV5, or PNG deduplicate reliably.
func PixelHash(img *image.NRGBA) string {
	h := sha256.New()
	var dim [8]byte
	b := img.Bounds()
	binary.LittleEndian.PutUint32(dim[0:4], uint32(b.Dx()))
	binary.LittleEndian.PutUint32(dim[4:8], uint32(b.Dy()))
	h.Write(dim[:])
	rowBytes := b.Dx() * 4
	for y := 0; y < b.Dy(); y++ {
		off := y * img.Stride
		h.Write(img.Pix[off : off+rowBytes])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// DecodeDIB parses a Windows CF_DIB or CF_DIBV5 buffer (BITMAPINFOHEADER / V4 / V5)
// into an *image.NRGBA. Supports 8/16/24/32-bit BI_RGB and 16/32-bit BI_BITFIELDS,
// both bottom-up (height > 0) and top-down (height < 0).
func DecodeDIB(data []byte) (*image.NRGBA, error) {
	if len(data) < 40 {
		return nil, fmt.Errorf("dib too small: %d bytes", len(data))
	}
	hdrSize := binary.LittleEndian.Uint32(data[0:4])
	if hdrSize < 40 || int(hdrSize) > len(data) {
		return nil, fmt.Errorf("invalid dib header size: %d (data len %d)", hdrSize, len(data))
	}

	rawW := int32(binary.LittleEndian.Uint32(data[4:8]))
	rawH := int32(binary.LittleEndian.Uint32(data[8:12]))
	planes := binary.LittleEndian.Uint16(data[12:14])
	bitCount := binary.LittleEndian.Uint16(data[14:16])
	compression := binary.LittleEndian.Uint32(data[16:20])
	clrUsed := binary.LittleEndian.Uint32(data[32:36])

	if planes != 1 {
		return nil, fmt.Errorf("unsupported dib planes: %d", planes)
	}
	if rawW <= 0 || rawH == 0 {
		return nil, fmt.Errorf("invalid dib dimensions: %dx%d", rawW, rawH)
	}
	topDown := rawH < 0
	w := int(rawW)
	h := int(rawH)
	if topDown {
		h = -h
	}
	if w > maxImageDim || h > maxImageDim || int64(w)*int64(h) > maxImagePixels {
		return nil, fmt.Errorf("dib dimensions exceed limits: %dx%d", w, h)
	}

	offset := int(hdrSize)
	var rMask, gMask, bMask, aMask uint32

	switch compression {
	case biRGB:
		if bitCount == 16 {
			rMask, gMask, bMask = 0x7C00, 0x03E0, 0x001F
		}
	case biBitFields, biAlphaBitFields:
		if bitCount != 16 && bitCount != 32 {
			return nil, fmt.Errorf("BI_BITFIELDS unsupported for %d-bit dib", bitCount)
		}
		if hdrSize >= 56 {
			rMask = binary.LittleEndian.Uint32(data[40:44])
			gMask = binary.LittleEndian.Uint32(data[44:48])
			bMask = binary.LittleEndian.Uint32(data[48:52])
			aMask = binary.LittleEndian.Uint32(data[52:56])
		} else {
			maskBytes := 12
			if compression == biAlphaBitFields {
				maskBytes = 16
			}
			if offset+maskBytes > len(data) {
				return nil, errors.New("dib truncated before bitfield masks")
			}
			rMask = binary.LittleEndian.Uint32(data[offset : offset+4])
			gMask = binary.LittleEndian.Uint32(data[offset+4 : offset+8])
			bMask = binary.LittleEndian.Uint32(data[offset+8 : offset+12])
			if compression == biAlphaBitFields {
				aMask = binary.LittleEndian.Uint32(data[offset+12 : offset+16])
			}
			offset += maskBytes
		}
	default:
		return nil, fmt.Errorf("unsupported dib compression: %d", compression)
	}

	var palette []byte
	if bitCount == 8 {
		numColors := int(clrUsed)
		if numColors == 0 {
			numColors = 256
		}
		if numColors > 256 {
			return nil, fmt.Errorf("invalid 8-bit palette size: %d", numColors)
		}
		palBytes := numColors * 4
		if offset+palBytes > len(data) {
			return nil, errors.New("dib truncated in color palette")
		}
		palette = data[offset : offset+palBytes]
		offset += palBytes
	} else if clrUsed > 0 && hdrSize == 40 && compression == biRGB {
		// Some legacy 24/32-bit DIBs include an optional color table.
		palBytes := int(clrUsed) * 4
		stride := ((w*int(bitCount) + 31) / 32) * 4
		if offset+palBytes+stride*h <= len(data) {
			offset += palBytes
		}
	}

	stride := ((w*int(bitCount) + 31) / 32) * 4
	if stride <= 0 || offset+stride*h > len(data) {
		return nil, fmt.Errorf("dib pixel buffer truncated: need %d bytes, have %d", offset+stride*h, len(data))
	}

	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	pix := data[offset:]

	switch bitCount {
	case 32:
		if compression == biRGB {
			hasNonZeroAlpha := false
			for row := 0; row < h; row++ {
				srcY := row
				if !topDown {
					srcY = h - 1 - row
				}
				srcRow := pix[srcY*stride : srcY*stride+w*4]
				dstRow := dst.Pix[row*dst.Stride : row*dst.Stride+w*4]
				for x := 0; x < w; x++ {
					si := x * 4
					b, g, r, a := srcRow[si], srcRow[si+1], srcRow[si+2], srcRow[si+3]
					if a != 0 {
						hasNonZeroAlpha = true
					}
					dstRow[si] = r
					dstRow[si+1] = g
					dstRow[si+2] = b
					dstRow[si+3] = a
				}
			}
			// Many Windows apps write 32-bit BGRX with zeroed alpha channel.
			if !hasNonZeroAlpha {
				for i := 3; i < len(dst.Pix); i += 4 {
					dst.Pix[i] = 0xFF
				}
			}
		} else {
			hasNonZeroAlpha := false
			for row := 0; row < h; row++ {
				srcY := row
				if !topDown {
					srcY = h - 1 - row
				}
				srcRow := pix[srcY*stride : srcY*stride+w*4]
				dstRow := dst.Pix[row*dst.Stride : row*dst.Stride+w*4]
				for x := 0; x < w; x++ {
					si := x * 4
					v := binary.LittleEndian.Uint32(srcRow[si : si+4])
					r := extractMaskedChannel(v, rMask)
					g := extractMaskedChannel(v, gMask)
					b := extractMaskedChannel(v, bMask)
					a := uint8(0xFF)
					if aMask != 0 {
						a = extractMaskedChannel(v, aMask)
						if a != 0 {
							hasNonZeroAlpha = true
						}
					}
					dstRow[si] = r
					dstRow[si+1] = g
					dstRow[si+2] = b
					dstRow[si+3] = a
				}
			}
			if aMask != 0 && !hasNonZeroAlpha {
				for i := 3; i < len(dst.Pix); i += 4 {
					dst.Pix[i] = 0xFF
				}
			}
		}

	case 24:
		for row := 0; row < h; row++ {
			srcY := row
			if !topDown {
				srcY = h - 1 - row
			}
			srcRow := pix[srcY*stride : srcY*stride+w*3]
			dstRow := dst.Pix[row*dst.Stride : row*dst.Stride+w*4]
			for x := 0; x < w; x++ {
				si := x * 3
				di := x * 4
				dstRow[di] = srcRow[si+2]
				dstRow[di+1] = srcRow[si+1]
				dstRow[di+2] = srcRow[si]
				dstRow[di+3] = 0xFF
			}
		}

	case 16:
		for row := 0; row < h; row++ {
			srcY := row
			if !topDown {
				srcY = h - 1 - row
			}
			srcRow := pix[srcY*stride : srcY*stride+w*2]
			dstRow := dst.Pix[row*dst.Stride : row*dst.Stride+w*4]
			for x := 0; x < w; x++ {
				v := uint32(binary.LittleEndian.Uint16(srcRow[x*2 : x*2+2]))
				di := x * 4
				dstRow[di] = extractMaskedChannel(v, rMask)
				dstRow[di+1] = extractMaskedChannel(v, gMask)
				dstRow[di+2] = extractMaskedChannel(v, bMask)
				if aMask != 0 {
					dstRow[di+3] = extractMaskedChannel(v, aMask)
				} else {
					dstRow[di+3] = 0xFF
				}
			}
		}

	case 8:
		maxIdx := len(palette) / 4
		for row := 0; row < h; row++ {
			srcY := row
			if !topDown {
				srcY = h - 1 - row
			}
			srcRow := pix[srcY*stride : srcY*stride+w]
			dstRow := dst.Pix[row*dst.Stride : row*dst.Stride+w*4]
			for x := 0; x < w; x++ {
				idx := int(srcRow[x])
				di := x * 4
				if idx < maxIdx {
					pi := idx * 4
					dstRow[di] = palette[pi+2]
					dstRow[di+1] = palette[pi+1]
					dstRow[di+2] = palette[pi]
				}
				dstRow[di+3] = 0xFF
			}
		}

	default:
		return nil, fmt.Errorf("unsupported dib bit depth: %d", bitCount)
	}

	return dst, nil
}

// EncodeDIB encodes any image.Image into a widely compatible 32-bit bottom-up BI_RGB CF_DIB buffer.
func EncodeDIB(img image.Image) ([]byte, error) {
	if img == nil {
		return nil, errors.New("nil image")
	}
	nrgba := ToNRGBA(img)
	b := nrgba.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid image dimensions: %dx%d", w, h)
	}

	const headerSize = 40
	pixelBytes := w * h * 4
	out := make([]byte, headerSize+pixelBytes)

	binary.LittleEndian.PutUint32(out[0:4], headerSize)
	binary.LittleEndian.PutUint32(out[4:8], uint32(int32(w)))
	binary.LittleEndian.PutUint32(out[8:12], uint32(int32(h))) // positive => bottom-up
	binary.LittleEndian.PutUint16(out[12:14], 1)               // planes
	binary.LittleEndian.PutUint16(out[14:16], 32)              // 32-bit BGRA
	binary.LittleEndian.PutUint32(out[16:20], biRGB)
	binary.LittleEndian.PutUint32(out[20:24], uint32(pixelBytes))

	dst := out[headerSize:]
	for row := 0; row < h; row++ {
		srcY := h - 1 - row
		srcRow := nrgba.Pix[srcY*nrgba.Stride : srcY*nrgba.Stride+w*4]
		dstRow := dst[row*w*4 : (row+1)*w*4]
		for x := 0; x < w; x++ {
			i := x * 4
			dstRow[i] = srcRow[i+2]   // B
			dstRow[i+1] = srcRow[i+1] // G
			dstRow[i+2] = srcRow[i]   // R
			dstRow[i+3] = srcRow[i+3] // A
		}
	}
	return out, nil
}

func extractMaskedChannel(val, mask uint32) uint8 {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	maxVal := mask >> shift
	if maxVal == 0 {
		return 0
	}
	raw := (val & mask) >> shift
	if maxVal == 255 {
		return uint8(raw)
	}
	return uint8((raw*255 + maxVal/2) / maxVal)
}
