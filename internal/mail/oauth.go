package mail

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const oauthScope = "offline_access openid profile https://outlook.office.com/IMAP.AccessAsUser.All https://outlook.office.com/SMTP.Send"

type DeviceCode struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
	Message         string `json:"message"`
}

func oauthBase(tenant string) string {
	if tenant == "" {
		tenant = "common"
	}
	return "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0"
}

// StartDeviceCode 发起微软设备码授权流程。
func StartDeviceCode(clientID, tenant string) (*DeviceCode, error) {
	if clientID == "" {
		return nil, fmt.Errorf("服务端未配置 MS_CLIENT_ID，无法使用 Outlook OAuth2")
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("scope", oauthScope)
	dc := &DeviceCode{}
	if err := postForm(oauthBase(tenant)+"/devicecode", form, dc); err != nil {
		return nil, err
	}
	return dc, nil
}

type tokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// PollDeviceCode 轮询设备码换取令牌。pending=true 表示用户尚未完成授权。
func PollDeviceCode(clientID, tenant, deviceCode string) (access, refresh string, expiry int64, pending bool, err error) {
	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	form.Set("client_id", clientID)
	form.Set("device_code", deviceCode)
	var tr tokenResp
	if e := postForm(oauthBase(tenant)+"/token", form, &tr); e != nil {
		return "", "", 0, false, e
	}
	if tr.Error != "" {
		if tr.Error == "authorization_pending" || tr.Error == "slow_down" {
			return "", "", 0, true, nil
		}
		return "", "", 0, false, fmt.Errorf("%s: %s", tr.Error, tr.ErrorDesc)
	}
	exp := time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second).Unix()
	return tr.AccessToken, tr.RefreshToken, exp, false, nil
}

// RefreshAccessToken 用刷新令牌获取新的访问令牌。
func RefreshAccessToken(clientID, tenant, refresh string) (access, newRefresh string, expiry int64, err error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("refresh_token", refresh)
	form.Set("scope", oauthScope)
	var tr tokenResp
	if e := postForm(oauthBase(tenant)+"/token", form, &tr); e != nil {
		return "", "", 0, e
	}
	if tr.Error != "" {
		return "", "", 0, fmt.Errorf("%s: %s", tr.Error, tr.ErrorDesc)
	}
	exp := time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second).Unix()
	nr := tr.RefreshToken
	if nr == "" {
		nr = refresh
	}
	return tr.AccessToken, nr, exp, nil
}

func postForm(endpoint string, form url.Values, out any) error {
	req, err := http.NewRequest("POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cl := newHTTPClient()
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("读取响应失败: %w", err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("解析响应失败: %s", string(b))
	}
	return nil
}
