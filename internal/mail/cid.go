package mail

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var dataImgRe = regexp.MustCompile(`(?i)<img([^>]*?)src="data:image/(png|jpe?g|gif|webp);base64,([^"]+)"([^>]*)>`)

// EmbedDataImages 把 HTML 中 data:image base64 内嵌图替换为 cid: 并写出临时文件。
// 返回改写后的 HTML、内嵌附件列表、清理函数、错误。
func EmbedDataImages(html, tmpDir string) (string, []OutgoingAttachment, func(), error) {
	var embeds []OutgoingAttachment
	var files []string
	cleanup := func() {
		for _, f := range files {
			_ = os.Remove(f)
		}
	}
	if html == "" || !strings.Contains(strings.ToLower(html), "data:image/") {
		return html, nil, cleanup, nil
	}
	_ = os.MkdirAll(tmpDir, 0o755)
	idx := 0
	out := dataImgRe.ReplaceAllStringFunc(html, func(m string) string {
		sub := dataImgRe.FindStringSubmatch(m)
		if len(sub) < 5 {
			return m
		}
		pre, kind, b64, post := sub[1], strings.ToLower(sub[2]), sub[3], sub[4]
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
		if err != nil || len(data) == 0 {
			return m
		}
		ext := ".png"
		ct := "image/png"
		switch kind {
		case "jpeg", "jpg":
			ext, ct = ".jpg", "image/jpeg"
		case "gif":
			ext, ct = ".gif", "image/gif"
		case "webp":
			ext, ct = ".webp", "image/webp"
		}
		idx++
		name := fmt.Sprintf("inline_%d_%d%s", time.Now().UnixNano(), idx, ext)
		full := filepath.Join(tmpDir, name)
		if err := os.WriteFile(full, data, 0o600); err != nil {
			return m
		}
		cid := fmt.Sprintf("img%d.%d@moormail", time.Now().UnixNano(), idx)
		files = append(files, full)
		embeds = append(embeds, OutgoingAttachment{Path: full, Filename: name, CID: cid, ContentType: ct, Inline: true})
		return fmt.Sprintf(`<img%ssrc="cid:%s"%s>`, pre, cid, post)
	})
	return out, embeds, cleanup, nil
}
