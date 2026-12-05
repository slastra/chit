package enrich

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"
)

func TestPrepareImageDownscalesLargeImage(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	for y := 0; y < 1000; y += 50 {
		for x := 0; x < 2000; x += 50 {
			src.Set(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, src); err != nil {
		t.Fatal(err)
	}

	jpegBytes, err := PrepareImage(&pngBuf)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(jpegBytes))
	if err != nil {
		t.Fatal(err)
	}
	if format != "jpeg" {
		t.Fatalf("format = %q, want jpeg", format)
	}
	if cfg.Width != 1280 || cfg.Height != 640 {
		t.Fatalf("size = %dx%d, want 1280x640", cfg.Width, cfg.Height)
	}
}

func TestExtractSafeLinksSkipsCredentialsAndAuthParams(t *testing.T) {
	text := `
		Check https://example.com/recipe#steps and https://example.com/recipe.
		Secret link: https://admin:pass123@internal.local/db
		Auth link: https://files.example.com/doc?id=42&token=secret123
		Signed link: https://cdn.example.com/a.pdf?sig=abc
		Good YouTube: https://youtu.be/dQw4w9WgXcQ!
	`
	got := ExtractSafeLinks(text)
	want := []string{
		"https://example.com/recipe",
		"https://youtu.be/dQw4w9WgXcQ",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractSafeLinks = %v, want %v", got, want)
	}
}

func TestAdaptiveVideoParams(t *testing.T) {
	if p := adaptiveVideoParams(45); p.fps != "1" || p.maxWidth != 1280 {
		t.Fatalf("short video params = %+v", p)
	}
	if p := adaptiveVideoParams(300); p.fps != "0.5" || p.maxWidth != 960 {
		t.Fatalf("medium video params = %+v", p)
	}
	if p := adaptiveVideoParams(1800); p.fps != "0.25" || p.maxSeconds != 600 {
		t.Fatalf("long video params = %+v", p)
	}
}
