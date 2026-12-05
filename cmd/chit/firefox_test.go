package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeFraming(t *testing.T) {
	var buf bytes.Buffer
	if err := writeNative(&buf, map[string]any{"id": 7, "method": "save"}); err != nil {
		t.Fatal(err)
	}
	if err := writeNative(&buf, map[string]any{"id": 8}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{7, 8} {
		b, err := readNative(&buf)
		if err != nil {
			t.Fatal(err)
		}
		var m struct{ ID int }
		if json.Unmarshal(b, &m); m.ID != want {
			t.Fatalf("read id %d, want %d", m.ID, want)
		}
	}
	// a length past the limit is refused before anything is allocated
	huge := []byte{0xff, 0xff, 0xff, 0xff}
	if _, err := readNative(bytes.NewReader(huge)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("a 4 GB frame = %v", err)
	}
}

func TestClipNote(t *testing.T) {
	media := &struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Data string `json:"data"`
	}{Name: "a.jpg", Data: "AA=="}
	for _, c := range []struct {
		clip        clip
		title, body string
	}{
		{clip{Kind: "page", PageURL: "https://a.example/", PageTitle: " A page "}, "A page", "https://a.example/"},
		{clip{Kind: "selection", PageURL: "https://a.example/", PageTitle: "A", Selection: " oat milk\n"}, "A", "oat milk\n\nhttps://a.example/"},
		// a picture that came along: the page is enough
		{clip{Kind: "image", PageURL: "https://a.example/", SrcURL: "https://cdn.example/a.jpg", Media: media}, "", "https://a.example/"},
		// one that didn't: its address too
		{clip{Kind: "image", PageURL: "https://a.example/", SrcURL: "https://cdn.example/a.jpg"}, "", "https://cdn.example/a.jpg\n\nhttps://a.example/"},
		// a streamed video's blob: address is useless later: left out
		{clip{Kind: "video", PageURL: "https://tube.example/w", PageTitle: "Clip", SrcURL: "blob:https://tube.example/9"}, "Clip", "https://tube.example/w"},
	} {
		title, body := clipNote(c.clip)
		if title != c.title || body != c.body {
			t.Errorf("clipNote(%+v) = %q, %q; want %q, %q", c.clip, title, body, c.title, c.body)
		}
	}
}

func TestClipName(t *testing.T) {
	for _, c := range [][3]string{
		{"sunset.jpg", "image/jpeg", "sunset.jpg"},
		{"image", "image/png", "image.png"},
		{"../../etc/passwd", "", "passwd"},
		{"", "video/mp4", "clip.mp4"},
	} {
		if got := clipName(c[0], c[1]); got != c[2] {
			t.Errorf("clipName(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
