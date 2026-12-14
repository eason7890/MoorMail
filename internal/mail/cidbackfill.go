package mail

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	gmail "github.com/emersion/go-message/mail"

	"moormail/internal/store"
)

// scanCIDParts 解析原始报文，返回 {sha256(内容): Content-ID}（仅图片类 part）。
func scanCIDParts(r io.Reader) map[string]string {
	out := map[string]string{}
	mr, err := gmail.CreateReader(r)
	if err != nil {
		return out
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		ct := p.Header.Get("Content-Type")
		if !strings.HasPrefix(strings.ToLower(ct), "image/") {
			continue
		}
		cid := strings.Trim(p.Header.Get("Content-ID"), "<> ")
		if cid == "" {
			continue
		}
		h := sha256.New()
		if _, err := io.Copy(h, io.LimitReader(p.Body, maxAttachBytes)); err != nil {
			continue
		}
		out[hex.EncodeToString(h.Sum(nil))] = cid
	}
	return out
}

// BackfillAttachmentCIDs 从已归档的原始 .eml 回填历史附件缺失的 Content-ID，
// 修复老邮件内联签名/logo 图片因缺 cid 而无法显示的问题。返回回填条数。
func BackfillAttachmentCIDs(st *store.Store, dataDir string, limit int) (int, error) {
	rows, err := st.ListAttachmentsMissingCID(limit)
	if err != nil {
		return 0, err
	}
	updated := 0
	var curMsg int64
	var cids map[string]string
	for _, a := range rows {
		if a.RawPath == "" {
			continue
		}
		if a.MessageID != curMsg {
			curMsg = a.MessageID
			cids = nil
			p := a.RawPath
			if !filepath.IsAbs(p) {
				p = filepath.Join(dataDir, p)
			}
			f, e := os.Open(p)
			if e != nil {
				continue
			}
			cids = scanCIDParts(f)
			f.Close()
		}
		if a.Hash == "" || cids == nil {
			continue
		}
		if cid, ok := cids[a.Hash]; ok && cid != "" {
			if e := st.SetAttachmentCID(a.ID, cid); e == nil {
				updated++
			}
		}
	}
	return updated, nil
}
