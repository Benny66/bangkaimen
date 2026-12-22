// Package auth 负责共用口令校验与无状态会话令牌的签发/校验。
//
// 令牌格式：base64url(JSON 载荷) + "." + base64url(HMAC-SHA256)。
// 签名密钥由共用口令派生，因此更换共用口令会让所有旧令牌自动失效。
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bangkaimeng/pkg/protocol"
)

// ErrInvalidToken 表示令牌缺失、格式错误、签名不符或已过期。
var ErrInvalidToken = errors.New("登录已过期，请重新登录")

// Claims 是令牌中的载荷。
type Claims struct {
	MemberID    uint   `json:"mid"`
	EnglishName string `json:"name"`
	ExpiresAt   int64  `json:"exp"`
}

// Manager 提供口令校验与令牌签发/校验。
type Manager struct {
	passwordHash [32]byte
	key          []byte
	sessionTTL   time.Duration
	now          func() time.Time
}

// Option 用于测试注入时钟。
type Option func(*Manager)

// WithClock 注入时间源（默认 time.Now）。
func WithClock(now func() time.Time) Option {
	return func(m *Manager) {
		if now != nil {
			m.now = now
		}
	}
}

// New 创建 Manager。共用口令不能为空（服务端配置层已校验，这里再兜底）。
func New(sharedPassword string, sessionTTL time.Duration, opts ...Option) (*Manager, error) {
	if strings.TrimSpace(sharedPassword) == "" {
		return nil, errors.New("共用口令不能为空")
	}
	if sessionTTL <= 0 {
		return nil, errors.New("会话有效期必须大于 0")
	}
	// 口令哈希用于常量时间比较；派生密钥用于 HMAC，两者都不保存口令明文。
	passwordHash := sha256.Sum256([]byte(sharedPassword))
	key := sha256.Sum256(append([]byte("bangkaimen-session:"), []byte(sharedPassword)...))
	m := &Manager{
		passwordHash: passwordHash,
		key:          key[:],
		sessionTTL:   sessionTTL,
		now:          time.Now,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m, nil
}

// VerifyPassword 以常量时间比较口令；长度不同也在哈希后比较，不提前返回。
func (m *Manager) VerifyPassword(input string) bool {
	sum := sha256.Sum256([]byte(input))
	return subtle.ConstantTimeCompare(sum[:], m.passwordHash[:]) == 1
}

// Issue 为成员签发令牌，返回令牌与过期时间（Unix 秒）。
func (m *Manager) Issue(memberID uint, englishName string) (string, int64, error) {
	if memberID == 0 || englishName == "" {
		return "", 0, errors.New("签发令牌缺少成员信息")
	}
	expiresAt := m.now().Add(m.sessionTTL).Unix()
	payload, err := json.Marshal(Claims{
		MemberID:    memberID,
		EnglishName: englishName,
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return "", 0, fmt.Errorf("序列化令牌载荷失败: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	sig := m.sign(encoded)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(sig), expiresAt, nil
}

// Verify 校验令牌并返回载荷；任何失败都统一返回 ErrInvalidToken。
func (m *Manager) Verify(token string) (Claims, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Claims{}, ErrInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return Claims{}, ErrInvalidToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	expected := m.sign(parts[0])
	if !hmac.Equal(sig, expected) {
		return Claims{}, ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return Claims{}, ErrInvalidToken
	}
	if claims.MemberID == 0 || claims.EnglishName == "" || claims.ExpiresAt <= 0 {
		return Claims{}, ErrInvalidToken
	}
	if m.now().Unix() >= claims.ExpiresAt {
		return Claims{}, ErrInvalidToken
	}
	return claims, nil
}

func (m *Manager) sign(encodedPayload string) []byte {
	mac := hmac.New(sha256.New, m.key)
	_, _ = mac.Write([]byte(encodedPayload)) // hash.Hash.Write 约定不返回错误
	return mac.Sum(nil)
}

// TokenTTL 返回当前配置的会话有效期。
func (m *Manager) TokenTTL() time.Duration {
	return m.sessionTTL
}

// 确保协议默认值与本包配合使用（避免文档与常量漂移）。
var _ = protocol.DefaultSessionTTL
