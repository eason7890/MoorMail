package mail

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"moormail/internal/store"
)

// CFMail 是 Cloudflare Temp Email HTTP API 返回的单封邮件。
type CFMail struct {
	ID        json.RawMessage `json:"id"`
	MessageID string          `json:"message_id"`
	Address   string          `json:"address"`
	Raw       string          `json:"raw"`
	CreatedAt string          `json:"created_at"`
	Source    string          `json:"source"`
}

type cfMailsResp struct {
	Results []CFMail `json:"results"`
	Count   int      `json:"count"`
}

func cfBase(acc *store.Account) string {
	return strings.TrimRight(strings.TrimSpace(acc.IMAPHost), "/")
}

// TestCFTempAPI 校验 Cloudflare Temp Email API 与地址凭证是否可用。
func TestCFTempAPI(acc *store.Account, credential string) error {
	base := cfBase(acc)
	if base == "" {
		return fmt.Errorf("API 地址为空")
	}
	if strings.TrimSpace(credential) == "" {
		return fmt.Errorf("邮箱地址凭证为空")
	}
	req, err := http.NewRequest("GET", base+"/api/mails?limit=1&offset=0", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(credential))
	resp, err := newHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return fmt.Errorf("凭证无效或无权限（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("API 返回 HTTP %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var r cfMailsResp
	if err := json.Unmarshal(b, &r); err != nil {
		return fmt.Errorf("API 响应解析失败")
	}
	return nil
}

// SyncCFTemp 通过 Cloudflare Temp Email HTTP API 拉取邮件并入库（仅收信，无 IMAP/SMTP）。
func SyncCFTemp(acc *store.Account, credential string, st *store.Store, opt SyncOptions) (SyncResult, error) {
	res := SyncResult{}
	base := cfBase(acc)
	if base == "" {
		return res, fmt.Errorf("API 地址为空")
	}
	credential = strings.TrimSpace(credential)
	if credential == "" {
		return res, fmt.Errorf("邮箱地址凭证为空")
	}
	folderID, err := st.UpsertFolder(&store.Folder{AccountID: acc.ID, Name: "INBOX", Path: "INBOX", Special: "inbox"})
	if err != nil {
		return res, err
	}
	res.Folders = 1

	const pageSize = 50
	budget := 48 << 20 // 单轮最多解析 48MB 原始报文，守住内存红线
	newCount := 0
	totalSeen := 0
	for page := 0; page < 6; page++ {
		offset := page * pageSize
		req, err := http.NewRequest("GET", fmt.Sprintf("%s/api/mails?limit=%d&offset=%d", base, pageSize, offset), nil)
		if err != nil {
			return res, err
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		resp, err := newHTTPClient().Do(req)
		if err != nil {
			return res, err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return res, fmt.Errorf("API HTTP %d", resp.StatusCode)
		}
		var r cfMailsResp
		if err := json.Unmarshal(b, &r); err != nil {
			return res, fmt.Errorf("API 响应解析失败: %w", err)
		}
		totalSeen = r.Count
		if len(r.Results) == 0 {
			break
		}
		for _, cm := range r.Results {
			if strings.TrimSpace(cm.Raw) == "" {
				continue
			}
			budget -= len(cm.Raw)
			if budget < 0 {
				break
			}
			mid := strings.TrimSpace(cm.MessageID)
			if mid == "" {
				mid = parseHeader([]byte(cm.Raw)).MessageID
			}
			if mid == "" {
				mid = "cf-api:" + strings.Trim(string(cm.ID), "\"")
			}
			if st.MessageExistsByMessageID(acc.ID, mid) {
				continue
			}
			uid := st.NextLocalUID(folderID)
			msgID, ierr := ImportRawWithID(st, acc, folderID, uid, []byte(cm.Raw), mid, opt.EmlDir, opt.AttachDir)
			if ierr != nil || msgID == 0 {
				continue
			}
			newCount++
			if opt.OnNewMessage != nil {
				if m, e := st.GetMessage(msgID); e == nil {
					opt.OnNewMessage(acc, &store.Folder{ID: folderID, AccountID: acc.ID, Name: "INBOX", Path: "INBOX", Special: "inbox"}, m)
				}
			}
		}
		if offset+len(r.Results) >= r.Count {
			break
		}
	}
	if opt.Progress != nil {
		opt.Progress("INBOX", newCount, newCount)
	}
	st.UpdateFolderSync(folderID, 0, 0, totalSeen)
	st.RecomputeUnread(folderID)
	res.Messages = newCount
	return res, nil
}
