package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// SessionTTL 是会话有效期。
const SessionTTL = 30 * 24 * time.Hour

// Sessions 签发无状态会话令牌：<base64url(exp|nonce)>.<base64url(HMAC)>。
// 令牌只证明「登录过」，不携带权限——管理面只有一档权限。
type Sessions struct {
	key []byte
	now func() time.Time
}

func NewSessions(key []byte) *Sessions {
	return &Sessions{key: key, now: time.Now}
}

func (s *Sessions) Issue() (string, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	expire := s.now().Add(SessionTTL).Unix()
	payload := base64.RawURLEncoding.EncodeToString(
		[]byte(strconv.FormatInt(expire, 10) + "|" + base64.RawURLEncoding.EncodeToString(nonce)),
	)
	return payload + "." + base64.RawURLEncoding.EncodeToString(s.sign(payload)), nil
}

// Valid 先验签名再验过期，签名不符时不暴露载荷内容。
func (s *Sessions) Valid(token string) bool {
	payload, signature, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	provided, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !hmac.Equal(s.sign(payload), provided) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return false
	}
	expireText, _, ok := strings.Cut(string(raw), "|")
	if !ok {
		return false
	}
	expire, err := strconv.ParseInt(expireText, 10, 64)
	if err != nil {
		return false
	}
	return s.now().Unix() < expire
}

func (s *Sessions) sign(payload string) []byte {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte("v2|" + payload))
	return mac.Sum(nil)
}
