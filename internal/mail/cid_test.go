package mail

import (
	"os"
	"strings"
	"testing"
)

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func TestEmbedDataImages(t *testing.T) {
	dir := t.TempDir()
	html := `<p>hi<img src="data:image/png;base64,` + tinyPNG + `"></p>`
	out, embeds, cleanup, err := EmbedDataImages(html, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(embeds) != 1 {
		t.Fatalf("embeds=%d", len(embeds))
	}
	if !strings.Contains(out, "cid:") || strings.Contains(out, "data:image") {
		t.Fatalf("html not rewritten: %s", out)
	}
	if embeds[0].CID == "" || !embeds[0].Inline {
		t.Fatalf("bad embed: %+v", embeds[0])
	}
	if _, err := os.Stat(embeds[0].Path); err != nil {
		t.Fatalf("embed file missing: %v", err)
	}
	cleanup()
	if _, err := os.Stat(embeds[0].Path); err == nil {
		t.Fatal("cleanup did not remove file")
	}
}
