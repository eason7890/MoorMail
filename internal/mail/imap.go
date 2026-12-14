package mail

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	imapc "github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/responses"
	message "github.com/emersion/go-message"
	gmail "github.com/emersion/go-message/mail"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"

	"moormail/internal/store"
)

const maxAttachBytes = 30 << 20 // 单附件最大 30MB

type SyncOptions struct {
	FetchLimit int
	AttachDir  string
	EmlDir     string
	Progress   func(folder string, done, total int)
	// OnNewMessage 仅在新邮件（非首次全量拉取）入库成功后回调，用于 AI 分析与通知。
	OnNewMessage func(acc *store.Account, folder *store.Folder, msg *store.Message)
}

type SyncResult struct {
	Folders  int `json:"folders"`
	Messages int `json:"messages"`
}

// charsetReader 为头部与正文提供 GBK/GB18030/GB2312/Big5 等字符集解码。
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	cs := strings.ToLower(strings.TrimSpace(charset))
	switch cs {
	case "", "utf-8", "utf8", "us-ascii", "ascii":
		return input, nil
	case "iso-8859-1", "latin1":
		return transform.NewReader(input, charmap.ISO8859_1.NewDecoder()), nil
	case "windows-1252", "cp1252":
		return transform.NewReader(input, charmap.Windows1252.NewDecoder()), nil
	case "gbk", "gb2312", "gb_2312-80", "x-gbk":
		return transform.NewReader(input, simplifiedchinese.GBK.NewDecoder()), nil
	case "gb18030":
		return transform.NewReader(input, simplifiedchinese.GB18030.NewDecoder()), nil
	case "big5", "big-5":
		return transform.NewReader(input, traditionalchinese.Big5.NewDecoder()), nil
	}
	return input, nil
}

func init() { message.CharsetReader = charsetReader }

var wordDecoder = &mime.WordDecoder{CharsetReader: charsetReader}

func decodeHeader(s string) string {
	if s == "" {
		return s
	}
	if out, err := wordDecoder.DecodeHeader(s); err == nil {
		return out
	}
	return s
}

func addrString(a *imap.Address) string {
	if a == nil {
		return ""
	}
	mailbox := a.MailboxName
	if a.HostName != "" {
		return mailbox + "@" + a.HostName
	}
	return mailbox
}

func joinAddrs(list []*imap.Address) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		if s := addrString(a); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

type parsedAttachment struct {
	filename    string
	contentType string
	cid         string
	data        []byte
}

func parseBody(r io.Reader) (textBody, htmlBody string, atts []parsedAttachment) {
	mr, err := gmail.CreateReader(r)
	if err != nil {
		return "", "", nil
	}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		ctRaw := p.Header.Get("Content-Type")
		ct := ctRaw
		params := map[string]string{}
		if mt, ps, err := mime.ParseMediaType(ctRaw); err == nil {
			ct = mt
			params = ps
		}
		dispRaw := p.Header.Get("Content-Disposition")
		disp := dispRaw
		if md, ps, err := mime.ParseMediaType(dispRaw); err == nil {
			disp = md
			for k, v := range ps {
				if _, ok := params[k]; !ok {
					params[k] = v
				}
			}
		}
		if ct == "" {
			ct = "text/plain"
		}
		filename := params["filename"]
		if filename == "" {
			if ah, ok := p.Header.(*gmail.AttachmentHeader); ok {
				filename, _ = ah.Filename()
			}
		}
		if filename != "" {
			filename = html.UnescapeString(decodeHeader(filename))
		}
		cid := strings.Trim(p.Header.Get("Content-ID"), "<> ")

		switch {
		case strings.HasPrefix(ct, "text/plain") && disp != "attachment":
			b, _ := io.ReadAll(io.LimitReader(p.Body, maxAttachBytes))
			textBody += string(b)
		case strings.HasPrefix(ct, "text/html") && disp != "attachment":
			b, _ := io.ReadAll(io.LimitReader(p.Body, maxAttachBytes))
			htmlBody += string(b)
		case disp == "attachment" || filename != "" || (!strings.HasPrefix(ct, "multipart/") && !strings.HasPrefix(ct, "text/")):
			data, err := io.ReadAll(io.LimitReader(p.Body, maxAttachBytes))
			if err != nil {
				continue
			}
			if filename == "" {
				filename = "attachment"
			}
			atts = append(atts, parsedAttachment{filename: filename, contentType: ct, cid: cid, data: data})
		}
	}
	return
}

func dialIMAP(acc *store.Account) (*imapc.Client, error) {
	addr := fmt.Sprintf("%s:%d", acc.IMAPHost, acc.IMAPPort)
	d, err := NewDialer(resolveProxy(acc.Proxy))
	if err != nil {
		return nil, err
	}
	if acc.IMAPSSL {
		return imapc.DialWithDialerTLS(d, addr, &tls.Config{ServerName: acc.IMAPHost})
	}
	c, err := imapc.DialWithDialer(d, addr)
	if err != nil {
		return nil, err
	}
	if err := c.StartTLS(&tls.Config{ServerName: acc.IMAPHost}); err != nil {
		_ = c.Logout()
		return nil, err
	}
	return c, nil
}

func authIMAP(c *imapc.Client, acc *store.Account, plainPass string) error {
	if acc.AuthType == "oauth2" {
		return c.Authenticate(xoauth2Client{username: acc.Username, token: acc.AccessToken})
	}
	return c.Login(acc.Username, plainPass)
}

// xoauth2Client 实现 SASL XOAUTH2，用于 Outlook/Gmail 的 OAuth2 登录。
type xoauth2Client struct{ username, token string }

func (a xoauth2Client) Start() (string, []byte, error) {
	return "XOAUTH2", []byte("user=" + a.username + "\x01auth=Bearer " + a.token + "\x01\x01"), nil
}
func (a xoauth2Client) Next(challenge []byte) ([]byte, error) { return nil, nil }

func specialUse(name string, attrs []string) string {
	for _, a := range attrs {
		switch strings.ToLower(a) {
		case "\\sent":
			return "sent"
		case "\\drafts":
			return "drafts"
		case "\\trash":
			return "trash"
		case "\\junk":
			return "junk"
		case "\\archive":
			return "archive"
		case "\\inbox":
			return "inbox"
		}
	}
	ln := strings.ToLower(name)
	switch {
	case ln == "inbox" || strings.EqualFold(name, "INBOX"):
		return "inbox"
	case strings.Contains(ln, "sent"):
		return "sent"
	case strings.Contains(ln, "draft"):
		return "drafts"
	case strings.Contains(ln, "trash") || strings.Contains(ln, "deleted"):
		return "trash"
	case strings.Contains(ln, "junk") || strings.Contains(ln, "spam"):
		return "junk"
	case strings.Contains(ln, "archive"):
		return "archive"
	}
	return ""
}

// SyncAccount 登录 IMAP，列出文件夹并增量抓取新邮件入库。
func SyncAccount(acc *store.Account, plainPass string, st *store.Store, opt SyncOptions) (*SyncResult, error) {
	c, err := dialIMAP(acc)
	if err != nil {
		return nil, err
	}
	defer c.Logout()

	if err := authIMAP(c, acc, plainPass); err != nil {
		return nil, fmt.Errorf("登录失败: %w", err)
	}
	if neteaseHost(acc.IMAPHost) {
		sendID(c)
	}

	mailboxes := make(chan *imap.MailboxInfo, 50)
	done := make(chan error, 1)
	go func() { done <- c.List("", "*", mailboxes) }()

	var boxes []*imap.MailboxInfo
	for mb := range mailboxes {
		boxes = append(boxes, mb)
	}
	if err := <-done; err != nil {
		return nil, fmt.Errorf("列出文件夹失败: %w", err)
	}

	res := &SyncResult{}
	hadErr := false
	for _, mb := range boxes {
		if hasAttr(mb.Attributes, "\\Noselect") {
			continue
		}
		// 跳过虚拟视图文件夹（All Mail / Important / Starred），它们只是其它文件夹邮件的镜像，
		// 逐一同步会造成同一 Message-ID 在多个文件夹重复入库。
		if isVirtualFolder(mb.Name, mb.Attributes) {
			continue
		}
		folder := &store.Folder{
			AccountID: acc.ID,
			Name:      decodeHeader(mb.Name),
			Path:      mb.Name,
			Special:   specialUse(mb.Name, mb.Attributes),
		}
		folderID, err := st.UpsertFolder(folder)
		if err != nil {
			continue
		}
		res.Folders++
		n, err := syncFolder(c, acc, st, folderID, mb.Name, opt)
		if err != nil {
			hadErr = true
			_ = st.SetAccountLastError(acc.ID, fmt.Sprintf("同步文件夹 %s 失败: %v", mb.Name, err))
			continue
		}
		res.Messages += n
	}
	if !hadErr {
		_ = st.ClearAccountLastError(acc.ID)
	}
	return res, nil
}

func hasAttr(attrs []string, want string) bool {
	for _, a := range attrs {
		if strings.EqualFold(a, want) {
			return true
		}
	}
	return false
}

// isVirtualFolder 判断是否为只读/镜像性质的虚拟文件夹（不应单独同步，否则重复入库）。
func isVirtualFolder(name string, attrs []string) bool {
	if hasAttr(attrs, "\\All") || hasAttr(attrs, "\\Important") || hasAttr(attrs, "\\Flagged") {
		return true
	}
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "all mail", "[gmail]/all mail", "所有邮件", "[gmail]/所有邮件",
		"important", "[gmail]/important", "重要", "[gmail]/重要",
		"starred", "[gmail]/starred", "已加星标", "[gmail]/已加星标":
		return true
	}
	return false
}

func syncFolder(c *imapc.Client, acc *store.Account, st *store.Store, folderID int64, path string, opt SyncOptions) (int, error) {
	mbox, err := c.Select(path, true)
	if err != nil {
		return 0, err
	}
	folder, err := st.GetFolder(folderID)
	if err != nil {
		return 0, err
	}
	lastUID := folder.LastUID
	if folder.UIDValidity != 0 && folder.UIDValidity != mbox.UidValidity {
		// UIDVALIDITY 变更：旧 UID 映射全部失效，先清空该文件夹本地存量再全量重拉，
		// 否则新旧 UID 会互相冲突导致重复入库或错位丢信。
		_ = st.ClearFolderMessages(folderID)
		lastUID = 0
	}

	section := &imap.BodySectionName{}
	// 说明：不请求 ENVELOPE。部分企业邮（如腾讯 exmail）返回的 ENVELOPE 字段不完整，
	// go-imap 解析会报 “ENVELOPE doesn't contain 10 fields” 并中断整个文件夹同步；
	// 改为只用 UID/Flags/Size + 正文，主题/收发件人/日期由本地 parseHeader 解析。
	items := []imap.FetchItem{imap.FetchFlags, imap.FetchUid, imap.FetchRFC822Size, section.FetchItem()}
	if opt.Progress != nil {
		opt.Progress(path, 0, int(mbox.Messages))
	}

	count := 0
	processed := 0
	maxUID := lastUID

	if mbox.Messages == 0 {
		st.UpdateFolderSync(folderID, mbox.UidValidity, lastUID, 0)
		return 0, nil
	}

	if lastUID == 0 {
		// 首次同步（或 UIDVALIDITY 变化）：可按上限截取，0 表示全部；分批拉取避免大邮箱爆内存。
		start := uint32(1)
		if opt.FetchLimit > 0 && mbox.Messages > uint32(opt.FetchLimit) {
			start = mbox.Messages - uint32(opt.FetchLimit) + 1
		}
		const batch uint32 = 200
		for b := start; b <= mbox.Messages; b += batch {
			end := b + batch - 1
			if end > mbox.Messages {
				end = mbox.Messages
			}
			seq := new(imap.SeqSet)
			seq.AddRange(b, end)
			messages := make(chan *imap.Message, 1)
			done := make(chan error, 1)
			go func() { done <- c.Fetch(seq, items, messages) }()
			for msg := range messages {
				if msg.Uid > maxUID {
					maxUID = msg.Uid
				}
				if _, ok := storeOneMessage(st, acc, folderID, section, msg, opt); ok {
					count++
				}
				processed++
			}
			if opt.Progress != nil {
				opt.Progress(path, processed, int(mbox.Messages))
			}
			if err := <-done; err != nil {
				return count, err
			}
		}
	} else {
		// 增量：若无新邮件（UidNext <= lastUID+1 且远端数量未增长）直接跳过，避免重复下载。
		// 注意：部分自建/企业邮件服务器 SELECT 返回的 UIDNEXT 会滞后甚至恒为旧值，
		// 若只看 UIDNEXT 会误判「没有新邮件」，导致新收件永远同步不下来；
		// 因此必须同时对比远端邮件总数 mbox.Messages 与本地 folder.Total。
		localCount := st.CountFolderMessages(folderID)
		if mbox.UidNext > 0 && lastUID+1 >= mbox.UidNext && int(mbox.Messages) <= localCount {
			st.UpdateFolderSync(folderID, mbox.UidValidity, lastUID, int(mbox.Messages))
			return 0, nil
		}
		// 增量：UID > lastUID 的新邮件
		seq := new(imap.SeqSet)
		seq.AddRange(lastUID+1, 0)
		messages := make(chan *imap.Message, 1)
		done := make(chan error, 1)
		go func() { done <- c.UidFetch(seq, items, messages) }()
		for msg := range messages {
			if msg.Uid <= lastUID {
				continue
			}
			if msg.Uid > maxUID {
				maxUID = msg.Uid
			}
			if nm, ok := storeOneMessage(st, acc, folderID, section, msg, opt); ok {
				count++
				if opt.OnNewMessage != nil && folder != nil {
					opt.OnNewMessage(acc, folder, nm)
				}
			}
		}
		if err := <-done; err != nil {
			return count, err
		}
		// 兜底：远端总数增长但 UID 增量没抓到（UIDNEXT 滞后/UID 不连续/服务端异常），
		// 按序列补抓最近一小段，靠 (account,folder,uid) 唯一约束自动去重。
		localCount = st.CountFolderMessages(folderID)
		if count == 0 && int(mbox.Messages) > localCount {
			delta := int(mbox.Messages) - localCount
			n := delta + 5
			if n < 10 {
				n = 10
			}
			if n > 100 {
				n = 100
			}
			startSeq := int(mbox.Messages) - n + 1
			if startSeq < 1 {
				startSeq = 1
			}
			fseq := new(imap.SeqSet)
			fseq.AddRange(uint32(startSeq), mbox.Messages)
			fm := make(chan *imap.Message, 1)
			fdone := make(chan error, 1)
			go func() { fdone <- c.Fetch(fseq, items, fm) }()
			for msg := range fm {
				if msg.Uid > maxUID {
					maxUID = msg.Uid
				}
				if nm, ok := storeOneMessage(st, acc, folderID, section, msg, opt); ok {
					count++
					if opt.OnNewMessage != nil && folder != nil {
						opt.OnNewMessage(acc, folder, nm)
					}
				}
			}
			if err := <-fdone; err != nil {
				return count, err
			}
		}
	}

	if opt.Progress != nil {
		opt.Progress(path, processed, processed)
	}
	// 与远端对齐：清理服务端已删除/移走的邮件（仅真实 UID，排除导入高位本地 UID）。
	reconcileFolderUIDs(c, st, folderID)
	st.UpdateFolderSync(folderID, mbox.UidValidity, maxUID, int(mbox.Messages))
	st.RecomputeUnread(folderID)
	return count, nil
}

// reconcileFolderUIDs 对比本地与远端 UID 集合，删除远端已不存在的邮件。
func reconcileFolderUIDs(c *imapc.Client, st *store.Store, folderID int64) {
	remote, err := c.UidSearch(&imap.SearchCriteria{})
	if err != nil {
		return
	}
	keep := make(map[uint32]bool, len(remote))
	for _, u := range remote {
		keep[u] = true
	}
	locals, err := st.ListLocalUIDs(folderID)
	if err != nil {
		return
	}
	var gone []uint32
	for _, u := range locals {
		if !keep[u] {
			gone = append(gone, u)
		}
	}
	if len(gone) > 0 {
		_ = st.PurgeByUIDs(folderID, gone)
	}
}

// storeOneMessage 解析并入库单封邮件（原文归档/附件/会话/规则），返回新增数量(0/1)。
// 全程流式：整封报文先 io.Copy 到临时 .eml，再基于 *os.File 流式解析 MIME，
// 附件经 TeeReader 边写临时文件边算 sha256，最后原子 rename 到 CAS，杜绝 90MB 内存峰值。
func storeOneMessage(st *store.Store, acc *store.Account, folderID int64, section *imap.BodySectionName, msg *imap.Message, opt SyncOptions) (*store.Message, bool) {
	m := buildMessage(acc, folderID, msg, section)
	if m == nil {
		return nil, false
	}
	body := msg.GetBody(section)
	if body == nil {
		return nil, false
	}
	tmpDir := opt.EmlDir
	if tmpDir == "" {
		tmpDir = os.TempDir()
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, false
	}
	tmpEml, err := os.CreateTemp(tmpDir, "sync_*.eml")
	if err != nil {
		return nil, false
	}
	tmpName := tmpEml.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmpEml, io.LimitReader(body, 60<<20)); err != nil {
		tmpEml.Close()
		return nil, false
	}
	if err := tmpEml.Close(); err != nil {
		return nil, false
	}

	f, err := os.Open(tmpName)
	if err != nil {
		return nil, false
	}
	// 仅读取头部区（前 64KB）提取 In-Reply-To / References，避免整封读入内存。
	hdr := make([]byte, 64<<10)
	n, _ := io.ReadFull(f, hdr)
	headerText := hdr[:n]
	// 用本地 Header 解析补齐主题/收发件人/日期/Message-ID（不依赖服务器 ENVELOPE，
	// 规避腾讯企业邮等返回不完整 ENVELOPE 导致整文件夹同步中断）。
	if hm := parseHeader(headerText); hm != nil {
		m.Subject = hm.Subject
		m.FromName = hm.FromName
		m.FromAddr = hm.FromAddr
		m.ToAddrs = hm.ToAddrs
		m.CcAddrs = hm.CcAddrs
		if hm.MessageID != "" {
			m.MessageID = hm.MessageID
		}
		if hm.Date > 0 {
			m.Date = hm.Date
		}
	}
	if h := extractHeader(headerText, "In-Reply-To"); h != "" {
		m.InReplyTo = h
	}
	if h := extractHeader(headerText, "References"); h != "" {
		m.Refs = h
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, false
	}
	atts, text, htmlb := parseBodyStream(f, opt.AttachDir)
	f.Close()

	if htmlb != "" {
		m.BodyHTML = SanitizeHTML(htmlb)
	}
	if text == "" && htmlb != "" {
		text = HTMLToText(htmlb)
	}
	// 纯文本 part 也可能被塞入 CSS/注释，生成摘要前统一整块清理并折叠空白。
	text = strings.Join(strings.Fields(StripCSSBlocks(text)), " ")
	m.BodyText = text
	m.Snippet = Snippet(text, 140)
	m.HasAttach = len(atts) > 0
	if opt.EmlDir != "" {
		m.RawPath = saveRawEmailFromFile(opt.EmlDir, acc.ID, folderID, msg.Uid, tmpName)
	}
	msgID, err := st.InsertMessage(m)
	if err != nil || msgID == 0 {
		return nil, false
	}
	for _, a := range atts {
		_ = st.AddAttachment(&store.Attachment{
			MessageID:   msgID,
			Filename:    a.filename,
			ContentType: a.contentType,
			Size:        a.size,
			Path:        a.rel,
			Hash:        a.hash,
			CID:         a.cid,
		})
	}
	if m.FromAddr != "" {
		_, _ = st.EnsureContactAuto(m.FromName, m.FromAddr)
	}
	for _, e := range splitEmailList(m.ToAddrs) {
		_, _ = st.EnsureContactAuto("", e)
	}
	for _, e := range splitEmailList(m.CcAddrs) {
		_, _ = st.EnsureContactAuto("", e)
	}
	st.AssignThread(msgID, acc.ID, m.MessageID, m.InReplyTo, m.Refs)
	st.ApplyRules(msgID, acc.ID, m.Subject, m.FromAddr, m.ToAddrs, m.BodyText)
	m.ID = msgID
	return m, true
}

// streamedAttachment 是流式解析出的附件元数据（文件已落 CAS）。
type streamedAttachment struct {
	filename    string
	contentType string
	cid         string
	hash        string
	rel         string
	size        int64
}

// parseBodyStream 从 *os.File 流式解析 MIME：正文有界读入，附件边写临时文件边算哈希。
func parseBodyStream(r io.Reader, attachDir string) (atts []streamedAttachment, textBody, htmlBody string) {
	mr, err := gmail.CreateReader(r)
	if err != nil {
		return nil, "", ""
	}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		ctRaw := p.Header.Get("Content-Type")
		ct := ctRaw
		params := map[string]string{}
		if mt, ps, err := mime.ParseMediaType(ctRaw); err == nil {
			ct = mt
			params = ps
		}
		dispRaw := p.Header.Get("Content-Disposition")
		disp := dispRaw
		if md, ps, err := mime.ParseMediaType(dispRaw); err == nil {
			disp = md
			for k, v := range ps {
				if _, ok := params[k]; !ok {
					params[k] = v
				}
			}
		}
		if ct == "" {
			ct = "text/plain"
		}
		filename := params["filename"]
		if filename == "" {
			if ah, ok := p.Header.(*gmail.AttachmentHeader); ok {
				filename, _ = ah.Filename()
			}
		}
		if filename != "" {
			filename = html.UnescapeString(decodeHeader(filename))
		}
		cid := strings.Trim(p.Header.Get("Content-ID"), "<> ")

		switch {
		case strings.HasPrefix(ct, "text/plain") && disp != "attachment":
			b, _ := io.ReadAll(io.LimitReader(p.Body, 5<<20))
			textBody += string(b)
		case strings.HasPrefix(ct, "text/html") && disp != "attachment":
			b, _ := io.ReadAll(io.LimitReader(p.Body, 8<<20))
			htmlBody += string(b)
		case disp == "attachment" || filename != "" || (!strings.HasPrefix(ct, "multipart/") && !strings.HasPrefix(ct, "text/")):
			if filename == "" {
				filename = "attachment"
			}
			att, ok := streamAttachment(p.Body, attachDir, filename, ct, cid)
			if ok {
				atts = append(atts, att)
			}
		}
	}
	return atts, textBody, htmlBody
}

// streamAttachment 把单个附件流式写入临时文件并同步计算 sha256，原子 rename 到 CAS。
func streamAttachment(r io.Reader, attachDir, filename, contentType, cid string) (streamedAttachment, bool) {
	if attachDir == "" {
		_, _ = io.Copy(io.Discard, io.LimitReader(r, maxAttachBytes))
		return streamedAttachment{}, false
	}
	tmpDir := filepath.Join(attachDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return streamedAttachment{}, false
	}
	tmp, err := os.CreateTemp(tmpDir, "att_*")
	if err != nil {
		return streamedAttachment{}, false
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, maxAttachBytes))
	if err != nil {
		tmp.Close()
		return streamedAttachment{}, false
	}
	if err := tmp.Close(); err != nil {
		return streamedAttachment{}, false
	}
	hexh := hex.EncodeToString(h.Sum(nil))
	dir := filepath.Join(attachDir, hexh[0:2], hexh[2:4])
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return streamedAttachment{}, false
	}
	full := filepath.Join(dir, hexh)
	if _, statErr := os.Stat(full); statErr != nil {
		if err := os.Rename(tmpName, full); err != nil {
			return streamedAttachment{}, false
		}
	}
	rel := full
	if rp, e := filepath.Rel(filepath.Dir(attachDir), full); e == nil {
		rel = rp
	}
	return streamedAttachment{filename: filename, contentType: contentType, cid: cid, hash: hexh, rel: rel, size: size}, true
}

// saveRawEmailFromFile 把临时 .eml 原子移动到归档路径 /data/eml/<account>/<folder>/<uid>.eml。
func saveRawEmailFromFile(emlDir string, accID, folderID int64, uid uint32, tmpName string) string {
	dir := filepath.Join(emlDir, fmt.Sprintf("%d", accID), fmt.Sprintf("%d", folderID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	full := filepath.Join(dir, fmt.Sprintf("%d.eml", uid))
	if err := os.Rename(tmpName, full); err != nil {
		// 跨设备等场景退化为复制
		src, e := os.Open(tmpName)
		if e != nil {
			return ""
		}
		defer src.Close()
		dst, e2 := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if e2 != nil {
			return ""
		}
		_, _ = io.Copy(dst, src)
		dst.Close()
	}
	if rp, e := filepath.Rel(filepath.Dir(emlDir), full); e == nil {
		return rp
	}
	return full
}

func buildMessage(acc *store.Account, folderID int64, msg *imap.Message, section *imap.BodySectionName) *store.Message {
	env := msg.Envelope
	m := &store.Message{
		AccountID: acc.ID,
		FolderID:  folderID,
		UID:       msg.Uid,
		Size:      int64(msg.Size),
		Date:      time.Now().Unix(),
	}
	if env != nil {
		m.Subject = decodeHeader(env.Subject)
		if len(env.From) > 0 {
			m.FromName = decodeHeader(env.From[0].PersonalName)
			m.FromAddr = addrString(env.From[0])
		}
		m.ToAddrs = joinAddrs(env.To)
		m.CcAddrs = joinAddrs(env.Cc)
		m.MessageID = env.MessageId
		if !env.Date.IsZero() {
			m.Date = env.Date.Unix()
		}
	}
	if m.Subject == "" {
		m.Subject = "(无主题)"
	}
	m.Seen = hasAttr(msg.Flags, imap.SeenFlag)
	m.Flags = strings.Join(msg.Flags, " ")
	return m
}

func saveAttachments(st *store.Store, acc *store.Account, msgID int64, atts []parsedAttachment, attachDir string) {
	if len(atts) == 0 {
		return
	}
	for _, a := range atts {
		h := sha256.Sum256(a.data)
		hexh := hex.EncodeToString(h[:])
		dir := filepath.Join(attachDir, hexh[0:2], hexh[2:4])
		_ = os.MkdirAll(dir, 0o755)
		full := filepath.Join(dir, hexh)
		if _, err := os.Stat(full); err != nil {
			if err := os.WriteFile(full, a.data, 0o644); err != nil {
				continue
			}
		}
		rel := full
		if r, e := filepath.Rel(filepath.Dir(attachDir), full); e == nil {
			rel = r
		}
		_ = st.AddAttachment(&store.Attachment{
			MessageID:   msgID,
			Filename:    a.filename,
			ContentType: a.contentType,
			Size:        int64(len(a.data)),
			Path:        rel,
			Hash:        hexh,
			CID:         a.cid,
		})
	}
}

// saveRawEmail 把原始 RFC822 报文归档到 /data/eml/<account>/<folder>/<uid>.eml
func saveRawEmail(emlDir string, accID, folderID int64, uid uint32, raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	dir := filepath.Join(emlDir, fmt.Sprintf("%d", accID), fmt.Sprintf("%d", folderID))
	_ = os.MkdirAll(dir, 0o755)
	full := filepath.Join(dir, fmt.Sprintf("%d.eml", uid))
	if err := os.WriteFile(full, raw, 0o644); err != nil {
		return ""
	}
	if r, e := filepath.Rel(filepath.Dir(emlDir), full); e == nil {
		return r
	}
	return full
}

func sanitizeFilename(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.ReplaceAll(name, "/", "_")
	// 去掉控制字符与前后多余点，防止 Zip Slip / 隐藏文件
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" || name == "." || name == ".." || strings.Contains(name, "..") {
		name = "attachment"
	}
	return name
}

// SanitizeFilename 对外暴露安全文件名处理（供 ZIP 打包等复用）。
func SanitizeFilename(name string) string { return sanitizeFilename(name) }

// extractHeader 从原始报文头中取指定字段（支持折行）。
func extractHeader(raw []byte, name string) string {
	lower := strings.ToLower(name)
	var val string
	collecting := false
	for _, ln := range strings.Split(string(raw), "\n") {
		t := strings.TrimRight(ln, "\r")
		if t == "" {
			break
		}
		if collecting {
			if strings.HasPrefix(t, " ") || strings.HasPrefix(t, "\t") {
				val += " " + strings.TrimSpace(t)
				continue
			}
			break
		}
		if idx := strings.Index(t, ":"); idx > 0 {
			if strings.ToLower(strings.TrimSpace(t[:idx])) == lower {
				val = strings.TrimSpace(t[idx+1:])
				collecting = true
			}
		}
	}
	return strings.TrimSpace(val)
}

// TestIMAPLogin 仅测试 IMAP 连接与登录（用于“添加/编辑邮箱”前的连通性校验）。
func TestIMAPLogin(acc *store.Account, plainPass string) error {
	c, err := dialIMAP(acc)
	if err != nil {
		return err
	}
	defer c.Logout()
	if err := authIMAP(c, acc, plainPass); err != nil {
		return err
	}
	if neteaseHost(acc.IMAPHost) {
		sendID(c)
	}
	return nil
}

// neteaseHost 判断是否为需要先发送 IMAP ID 命令的中文邮件服务商：
// 网易系（126/163/yeah/188）与腾讯系（QQ / 腾讯企业邮 exmail.qq.com）。
// 这些服务器不发送 ID 时可能限制登录、只返回部分邮件或出现「Unsafe Login」。
func neteaseHost(host string) bool {
	h := strings.ToLower(host)
	switch {
	case strings.HasSuffix(h, ".126.com"), strings.HasSuffix(h, ".163.com"),
		strings.HasSuffix(h, ".yeah.net"), strings.HasSuffix(h, ".188.com"),
		strings.HasSuffix(h, ".qq.com"), h == "imap.126.com", h == "imap.163.com",
		h == "imap.qq.com", h == "imap.exmail.qq.com":
		return true
	}
	return false
}

// sendID 发送 RFC 2971 ID 命令，规避网易系“未发送 ID 导致 SELECT 返回空/受限”的问题。
func sendID(c *imapc.Client) {
	cmd := &imap.Command{Name: "ID", Arguments: []interface{}{[]interface{}{
		"name", "moormail", "version", "2.0.1", "vendor", "moormail",
	}}}
	_, _ = c.Execute(cmd, responses.HandlerFunc(func(resp imap.Resp) error { return nil }))
}

func splitEmailList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		p = strings.TrimSpace(p)
		if strings.Contains(p, "@") {
			out = append(out, p)
		}
	}
	return out
}
