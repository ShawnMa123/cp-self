package clipboard

import (
	"reflect"
	"testing"
)

func TestUTF16RoundTrip(t *testing.T) {
	in := "Hello 世界 🚀\r\nLine 2"
	enc := EncodeUTF16Null(in)
	got := DecodeUTF16Null(enc)
	if got != in {
		t.Fatalf("UTF16 round-trip got %q, want %q", got, in)
	}
}

func TestHDROPRoundTrip(t *testing.T) {
	want := []string{
		`C:\Users\demo\report.pdf`,
		`D:\工作目录\截图 01.png`,
	}
	buf := BuildHDROP(want)
	got, err := ParseHDROP(buf)
	if err != nil {
		t.Fatalf("ParseHDROP: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseHDROP got %#v, want %#v", got, want)
	}
}
