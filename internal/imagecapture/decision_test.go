package imagecapture

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestChooseClipboardImage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		request Request
		want    Decision
	}{
		{
			name: "owner order",
			request: Request{Offers: []Offer{{Token: "public.jpeg"}, {Token: "public.png"}}, OwnerOrdered: true,
				Supported: []string{"image/png", "image/jpeg"}},
			want: Decision{Action: ReadEncoded, MIME: "image/jpeg", Token: "public.jpeg", Rank: 0, MaxBytes: 128 << 20},
		},
		{
			name: "no owner order",
			request: Request{Offers: []Offer{{Token: "image/tiff"}, {Token: "image/jpeg"}},
				Supported: []string{"image/tiff", "image/jpeg"}},
			want: Decision{Action: ReadEncoded, MIME: "image/jpeg", Token: "image/jpeg", Rank: 1, MaxBytes: 128 << 20},
		},
		{
			name: "duplicate alias keeps first instance",
			request: Request{Offers: []Offer{{Token: "NSTIFFPboardType"}, {Token: "public.tiff"}}, OwnerOrdered: true,
				Supported: []string{"image/tiff"}},
			want: Decision{Action: ReadEncoded, MIME: "image/tiff", Token: "NSTIFFPboardType", Rank: 0, MaxBytes: 128 << 20},
		},
		{
			name:    "unsupported image blocks bitmap fallback",
			request: Request{Offers: []Offer{{Token: "public.heic"}}, Supported: []string{"image/png"}, BitmapAvailable: true},
			want:    Decision{Action: Reject, Rank: -1, Code: Unsupported},
		},
		{
			name: "supported alternative follows unsupported",
			request: Request{Offers: []Offer{{Token: "public.heic"}, {Token: "public.jpeg"}}, OwnerOrdered: true,
				Supported: []string{"image/png", "image/jpeg"}},
			want: Decision{Action: ReadEncoded, MIME: "image/jpeg", Token: "public.jpeg", Rank: 1, MaxBytes: 128 << 20},
		},
		{
			name:    "bitmap only",
			request: Request{Offers: []Offer{{Token: "text/plain"}}, Supported: []string{"image/png"}, BitmapAvailable: true},
			want:    Decision{Action: DerivedBitmapPNG, MIME: "image/png", Rank: -1, MaxBytes: 64 << 20},
		},
		{
			name:    "host limit",
			request: Request{Offers: []Offer{{Token: "image/png"}}, Supported: []string{"image/png"}, HostMaxBytes: 8 << 20},
			want:    Decision{Action: ReadEncoded, MIME: "image/png", Token: "image/png", Rank: 0, MaxBytes: 8 << 20},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Choose(tc.request); got != tc.want {
				t.Fatalf("Choose() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestValidateEncodedContainer(t *testing.T) {
	t.Parallel()
	png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), make([]byte, 8)...)
	binary.BigEndian.PutUint32(png[16:20], 1)
	binary.BigEndian.PutUint32(png[20:24], 1)
	heic := []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic")
	heif := []byte("\x00\x00\x00\x10ftypmif1\x00\x00\x00\x00")
	cases := []struct {
		name string
		mime string
		data []byte
		want Code
	}{
		{"png", "image/png", png, ""},
		{"mismatched png", "image/jpeg", png, InvalidArgument},
		{"jpeg", "image/jpeg", []byte("\xff\xd8\xff\xe0\x00\x10JFIF"), ""},
		{"gif animation header", "image/gif", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00"), ""},
		{"webp animation header", "image/webp", []byte("RIFF\x0c\x00\x00\x00WEBPVP8X\x00\x00\x00\x00"), ""},
		{"heic with generic brand", "image/heic", heic, ""},
		{"heic is not heif", "image/heif", heic, InvalidArgument},
		{"heif", "image/heif", heif, ""},
		{"truncated", "image/tiff", []byte("II*\x00"), InvalidArgument},
		{"unknown", "image/avif", heif, Unsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Validate(tc.mime, bytes.NewReader(tc.data), int64(len(tc.data))); got != tc.want {
				t.Fatalf("Validate() = %q, want %q", got, tc.want)
			}
		})
	}
}
