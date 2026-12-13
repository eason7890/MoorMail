package mail

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"time"

	gmail "github.com/emersion/go-message/mail"

	"moormail/internal/store"
)

// parseHeader 从原始报文解析头信息。
func parseHeader(raw []byte) *store.Message {
	m := &store.Message{Date: time.Now().Unix()}
	mr, err := gmail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return m
	}
	h := mr.Header
	if s, e := h.Subject(); e == nil {
		m.Subject = decodeHeader(s)
	}
	if al, e := h.AddressList("From"); e == nil && len(al) > 0 {
		m.FromName = decodeHeader(al[0].Name)
		m.FromAddr = al[0].Address
	}
	if al, e := h.AddressList("To"); e == nil {
		var ps []string
		for _, a := range al {
			ps = append(ps, a.Address)
		}
		m.ToAddrs = strings.Join(ps, ", ")
	}
	if al, e := h.AddressList("Cc"); e == nil {
		var ps []string
		for _, a := range al {
			ps = append(ps, a.Address)
		}
		m.CcAddrs = strings.Join(ps, ", ")
	}
	if d, e := h.Date(); e == nil && !d.IsZero() {
		m.Date = d.Unix()
	}
	if id, e := h.MessageID(); e == nil {
		m.MessageID = id
	}
	m.InReplyTo = h.Get("In-Reply-To")
	m.Refs = h.Get("References")
	if m.Subject == "" {
		m.Subject = "(无主题)"
	}
	return m
}

// ImportRaw 解析一封原始报文（.eml 单封）并入库（含原文归档、附件、会话归并）。
func ImportRaw(st *store.Store, acc *store.Account, folderID int64, uid uint32, raw []byte, emlDir, attachDir string) (int64, error) {
	return ImportRawWithID(st, acc, folderID, uid, raw, "", emlDir, attachDir)
}

// ImportRawWithID 同 ImportRaw，但可指定 Message-ID（用于缺少 Header Message-ID 的 HTTP 邮件去重）。
func ImportRawWithID(st *store.Store, acc *store.Account, folderID int64, uid uint32, raw []byte, midOverride, emlDir, attachDir string) (int64, error) {
	m := parseHeader(raw)
	if midOverride != "" {
		m.MessageID = midOverride
	}
	m.AccountID = acc.ID
	m.FolderID = folderID
	m.UID = uid
	m.Size = int64(len(raw))
	text, htmlb, atts := parseBody(bytes.NewReader(raw))
	if htmlb != "" {
		m.BodyHTML = SanitizeHTML(htmlb)
	}
	if text == "" && htmlb != "" {
		text = HTMLToText(htmlb)
	}
	text = strings.Join(strings.Fields(StripCSSBlocks(text)), " ")
	m.BodyText = text
	m.Snippet = Snippet(text, 140)
	m.HasAttach = len(atts) > 0
	if emlDir != "" {
		m.RawPath = saveRawEmail(emlDir, acc.ID, folderID, uid, raw)
	}
	msgID, err := st.InsertMessage(m)
	if err != nil || msgID == 0 {
		return 0, err
	}
	saveAttachments(st, acc, msgID, atts, attachDir)
	st.AssignThread(msgID, acc.ID, m.MessageID, m.InReplyTo, m.Refs)
	return msgID, nil
}

// SplitMbox 把 mbox 内容拆成单封报文；单封 .eml 原样返回。
func SplitMbox(data []byte) [][]byte {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(s, "\n")
	var msgs [][]byte
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			msgs = append(msgs, []byte(strings.Join(cur, "\n")))
			cur = nil
		}
	}
	prevBlank := true
	for i, ln := range lines {
		trimmed := strings.TrimRight(ln, "\r")
		if i == 0 && strings.HasPrefix(trimmed, "From ") {
			// 跳过 mbox 首行分隔符
			continue
		}
		if prevBlank && strings.HasPrefix(trimmed, "From ") && len(cur) > 0 {
			flush()
			prevBlank = false
			continue
		}
		if strings.HasPrefix(ln, ">From ") {
			ln = ln[1:] // 还原 mboxrd 转义
		}
		cur = append(cur, ln)
		prevBlank = strings.TrimSpace(ln) == ""
	}
	flush()
	var out [][]byte
	for _, m := range msgs {
		if len(bytes.TrimSpace(m)) > 0 {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		out = [][]byte{data}
	}
	return out
}

// StreamMbox 流式解析 mbox（避免一次性 ReadAll 占满内存）；单封 .eml 原样回调一次。
func StreamMbox(r io.Reader, emit func([]byte) error) error {
	br := bufio.NewReaderSize(r, 1<<20)
	first, err := br.ReadString('\n')
	if err != nil && first == "" {
		return nil
	}
	if !strings.HasPrefix(strings.TrimRight(first, "\r\n"), "From ") {
		// 单封 .eml：整体作为一封（限制 64MB）
		rest, _ := io.ReadAll(io.LimitReader(io.MultiReader(strings.NewReader(first), br), 64<<20))
		if len(bytes.TrimSpace(rest)) > 0 {
			return emit(rest)
		}
		return nil
	}
	var cur []byte
	prevBlank := true
	for {
		line, lerr := br.ReadBytes('\n')
		if len(line) > 0 {
			str := strings.TrimRight(string(line), "\r\n")
			if prevBlank && strings.HasPrefix(str, "From ") {
				if len(bytes.TrimSpace(cur)) > 0 {
					if e := emit(cur); e != nil {
						return e
					}
					cur = nil
				}
				prevBlank = false
			} else {
				if bytes.HasPrefix(line, []byte(">From ")) {
					line = line[1:] // 还原 mboxrd 转义
				}
				cur = append(cur, line...)
				prevBlank = strings.TrimSpace(string(line)) == ""
			}
		}
		if lerr == io.EOF {
			break
		}
		if lerr != nil {
			return lerr
		}
	}
	if len(bytes.TrimSpace(cur)) > 0 {
		return emit(cur)
	}
	return nil
}
