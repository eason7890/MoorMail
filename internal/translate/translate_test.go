package translate

import "testing"

func TestDetectLang(t *testing.T) {
	cases := map[string]string{
		"Hello world": "en",
		"你好世界":        "zh-CN",
		"こんにちは":       "ja",
		"안녕하세요":       "ko",
		"Привет мир":  "ru",
	}
	for in, want := range cases {
		if got := detectLang(in); got != want {
			t.Errorf("detectLang(%q)=%q want %q", in, got, want)
		}
	}
}

func TestTokenizeAndTranslatable(t *testing.T) {
	segs := tokenizeHTML(`<p class="x">Hello <b>world</b></p>`)
	if len(segs) != 6 {
		t.Fatalf("segments=%d want 6", len(segs))
	}
	if !segs[0].isTag || segs[0].s != `<p class="x">` {
		t.Errorf("seg0=%+v", segs[0])
	}
	if segs[1].isTag || segs[1].s != "Hello " {
		t.Errorf("seg1=%+v", segs[1])
	}
	if !translatableText("Hello") || translatableText("  ,.!  ") {
		t.Error("translatableText wrong")
	}
}

func TestSplitChunks(t *testing.T) {
	chunks := splitChunks("line1\nline2\nline3", 6)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %v", chunks)
	}
}
