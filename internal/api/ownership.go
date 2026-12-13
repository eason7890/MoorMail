package api

import (
	"net/http"

	"moormail/internal/store"
)

// accountOwned 校验账号是否属于当前登录用户（防多用户 IDOR）。
func (s *Server) accountOwned(userID, accountID int64) bool {
	if accountID <= 0 {
		return false
	}
	acc, err := s.st.GetAccount(accountID)
	return err == nil && acc.UserID == userID
}

// msgOwned 取消息并校验归属。
func (s *Server) msgOwned(userID, msgID int64) (*store.Message, bool) {
	m, err := s.st.GetMessage(msgID)
	if err != nil {
		return nil, false
	}
	return m, s.accountOwned(userID, m.AccountID)
}

// accountOwnedMsg 便捷布尔版。
func (s *Server) accountOwnedMsg(userID, msgID int64) bool {
	_, ok := s.msgOwned(userID, msgID)
	return ok
}

// draftOwned 取草稿并校验归属。
func (s *Server) draftOwned(userID, draftID int64) (*store.Draft, bool) {
	d, err := s.st.GetDraft(draftID)
	if err != nil {
		return nil, false
	}
	return d, s.accountOwned(userID, d.AccountID)
}

// attachmentOwned 取附件并通过其所属邮件校验归属。
func (s *Server) attachmentOwned(userID, attID int64) (*store.Attachment, bool) {
	a, err := s.st.GetAttachment(attID)
	if err != nil {
		return nil, false
	}
	m, err := s.st.GetMessage(a.MessageID)
	if err != nil {
		return nil, false
	}
	return a, s.accountOwned(userID, m.AccountID)
}

// denyOwnership 统一返回 404，避免泄露资源是否存在。
func denyOwnership(w http.ResponseWriter) {
	writeErr(w, http.StatusNotFound, "资源不存在")
}
