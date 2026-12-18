package imgcodec

import (
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

func makeSampleNRGBA(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 37) % 256),
				G: uint8((y * 53) % 256),
				B: uint8(((x + y) * 19) % 256),
				A: 255,
			})
		}
	}
	return img
}

func TestEncodeDecodeDIBAndPNGRoundTrip(t *testing.T) {
	orig := makeSampleNRGBA(17, 11)
	// Add a semi-transparent pixel to verify alpha preservation.
	orig.SetNRGBA(3, 4, color.NRGBA{R: 120, G: 80, B: 200, A: 128})

	dib, err := EncodeDIB(orig)
	if err != nil {
		t.Fatalf("EncodeDIB: %v", err)
	}
	decodedDIB, err := DecodeDIB(dib)
	if err != nil {
		t.Fatalf("DecodeDIB: %v", err)
	}
	if PixelHash(orig) != PixelHash(decodedDIB) {
		t.Fatal("DIB round-trip pixel hash mismatch")
	}

	pngBytes, err := EncodePNG(decodedDIB)
	if err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}
	decodedPNG, err := DecodePNG(pngBytes)
	if err != nil {
		t.Fatalf("DecodePNG: %v", err)
	}
	if PixelHash(orig) != PixelHash(decodedPNG) {
		t.Fatal("PNG round-trip pixel hash mismatch")
	}
}

func TestDecodeDIB24BitAndStridePadding(t *testing.T) {
	// Width 5 -> 5*3 = 15 bytes -> padded stride = 16 bytes.
	const w, h = 5, 3
	stride := 16
	buf := make([]byte, 40+stride*h)
	binary.LittleEndian.PutUint32(buf[0:4], 40)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(w))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(h)) // bottom-up
	binary.LittleEndian.PutUint16(buf[12:14], 1)
	binary.LittleEndian.PutUint16(buf[14:16], 24)
	binary.LittleEndian.PutUint32(buf[16:20], biRGB)

	// Set top-left pixel (x=0, y=0) which is stored at bottom row (row h-1).
	off := 40 + (h-1)*stride
	buf[off+0] = 10  // B
	buf[off+1] = 20  // G
	buf[off+2] = 200 // R

	img, err := DecodeDIB(buf)
	if err != nil {
		t.Fatalf("DecodeDIB 24-bit: %v", err)
	}
	got := img.NRGBAAt(0, 0)
	want := color.NRGBA{R: 200, G: 20, B: 10, A: 255}
	if got != want {
		t.Fatalf("pixel (0,0) = %+v, want %+v", got, want)
	}
}

func TestDecodeDIB32BitZeroAlphaTreatedOpaque(t *testing.T) {
	// BGRX top-down (negative height) with alpha=0 for all pixels.
	const w, h = 4, 2
	buf := make([]byte, 40+w*h*4)
	binary.LittleEndian.PutUint32(buf[0:4], 40)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(w))
	hNeg := int32(-h)
	binary.LittleEndian.PutUint32(buf[8:12], uint32(hNeg))
	binary.LittleEndian.PutUint16(buf[12:14], 1)
	binary.LittleEndian.PutUint16(buf[14:16], 32)
	binary.LittleEndian.PutUint32(buf[16:20], biRGB)

	buf[40+0] = 55  // B
	buf[40+1] = 100 // G
	buf[40+2] = 210 // R
	buf[40+3] = 0   // A=0 (BGRX)

	img, err := DecodeDIB(buf)
	if err != nil {
		t.Fatalf("DecodeDIB BGRX: %v", err)
	}
	got := img.NRGBAAt(0, 0)
	if got.R != 210 || got.G != 100 || got.B != 55 || got.A != 255 {
		t.Fatalf("BGRX pixel = %+v, want opaque (210,100,55,255)", got)
	}
}

func TestDecodeDIBV5Bitfields(t *testing.T) {
	// BITMAPV5HEADER (124 bytes) with BI_BITFIELDS 32-bit BGRA masks.
	const w, h = 2, 2
	buf := make([]byte, 124+w*h*4)
	binary.LittleEndian.PutUint32(buf[0:4], 124)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(w))
	hNeg := int32(-h)
	binary.LittleEndian.PutUint32(buf[8:12], uint32(hNeg))
	binary.LittleEndian.PutUint16(buf[12:14], 1)
	binary.LittleEndian.PutUint16(buf[14:16], 32)
	binary.LittleEndian.PutUint32(buf[16:20], biBitFields)
	binary.LittleEndian.PutUint32(buf[40:44], 0x00FF0000) // R
	binary.LittleEndian.PutUint32(buf[44:48], 0x0000FF00) // G
	binary.LittleEndian.PutUint32(buf[48:52], 0x000000FF) // B
	binary.LittleEndian.PutUint32(buf[52:56], 0xFF000000) // A

	// Pixel (0,0): A=200, R=10, G=20, B=30 -> 0xC80A141E
	binary.LittleEndian.PutUint32(buf[124:128], 0xC80A141E)

	img, err := DecodeDIB(buf)
	if err != nil {
		t.Fatalf("DecodeDIB V5: %v", err)
	}
	got := img.NRGBAAt(0, 0)
	want := color.NRGBA{R: 10, G: 20, B: 30, A: 200}
	if got != want {
		t.Fatalf("V5 pixel = %+v, want %+v", got, want)
	}
}

func TestThumbnailAndCompositeBGRA(t *testing.T) {
	src := makeSampleNRGBA(640, 360)
	pngData, tw, th, err := MakeThumbnailPNG(src, 160, 56)
	if err != nil {
		t.Fatalf("MakeThumbnailPNG: %v", err)
	}
	if tw > 160 || th > 56 || tw <= 0 || th <= 0 {
		t.Fatalf("unexpected thumbnail dimensions: %dx%d", tw, th)
	}
	if len(pngData) == 0 {
		t.Fatal("empty thumbnail PNG")
	}

	// Test alpha compositing onto dark background (30,30,30).
	tiny := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	tiny.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 0})
	tiny.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	bgra := CompositeBGRA32BottomUp(tiny, 30, 40, 50)
	if bgra[0] != 50 || bgra[1] != 40 || bgra[2] != 30 || bgra[3] != 255 {
		t.Fatalf("transparent pixel composite got BGRA=%v, want [50 40 30 255]", bgra[0:4])
	}
	if bgra[4] != 0 || bgra[5] != 0 || bgra[6] != 255 || bgra[7] != 255 {
		t.Fatalf("opaque red pixel got BGRA=%v, want [0 0 255 255]", bgra[4:8])
	}
}
