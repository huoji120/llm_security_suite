// Package reviewwire defines the closed set of review records shared by the two binaries.
package reviewwire

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"golang.org/x/crypto/argon2"
)

type Source struct {
	Name      string `json:"name" yaml:"name"`
	Type      string `json:"type" yaml:"type"`
	Branch    string `json:"branch" yaml:"branch"`
	Directory bool   `json:"directory,omitempty"`
}

// Git sources always use local aliases. A directory check carries one
// operator-entered project path, never a command or a directory listing.
type DirectoryCheck struct {
	ID   string
	Path string
}

type Assignment struct {
	RemoteAPI         bool            `json:",omitempty"`
	Remote            *RemoteCommand  `json:",omitempty"`
	Check             *DirectoryCheck `json:",omitempty"`
	Completed         []int           `json:",omitempty"`
	Rounds            []int           `json:",omitempty"`
	Source            Source
	Task, Project     int64
	Kind, SHA, Cursor string
	Scope             string `json:",omitempty"`
	Agents, Minutes   int
	More              bool
}
type Submission struct {
	RemoteAPI            bool          `json:",omitempty"`
	ConversationAPI      bool          `json:",omitempty"`
	Result               *RemoteResult `json:",omitempty"`
	DirectoryAPI         bool          `json:",omitempty"`
	Git                  bool          `json:",omitempty"`
	CheckID, CheckStatus string        `json:",omitempty"`
	Digest               string        `json:",omitempty"`
	At                   int64
	Name, Platform       string
	Catalog              []Source
	Event                string
	Task, Project        int64
	SHA, Cursor          string
	Commits              []string
	Member, Part, Total  int
	Round                int
	Text, Failure        string
}

// The installation salt is public. Derive once per client, not per heartbeat.
// The routing tag is not a bearer credential: every message must authenticate.
func Key(password string, salt []byte) string {
	return hex.EncodeToString(argon2.IDKey([]byte(password), salt, 2, 32*1024, 2, 32))
}
func Tag(key string) string {
	h := sha256.Sum256([]byte("review-client:v2:" + key))
	return hex.EncodeToString(h[:])
}
func box(key string) (cipher.AEAD, error) {
	raw, err := hex.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("aes_key 必须是 64 位十六进制")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func Seal(key string, s Submission) ([]byte, error) {
	g, err := box(key)
	if err != nil {
		return nil, err
	}
	s.At = time.Now().Unix()
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, data, []byte("review/request/v2")), nil
}

// Bind every encrypted reply to the exact request; never accept a replayed
// assignment, even on an unauthenticated HTTP transport.
func SealReply(key string, request []byte, a Assignment) ([]byte, error) {
	g, err := box(key)
	if err != nil || len(request) < g.NonceSize() {
		return nil, errors.New("无效请求")
	}
	b, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, b, append([]byte("review/reply/v2:"), request[:g.NonceSize()]...)), nil
}
func OpenReply(key string, request, b []byte) (Assignment, error) {
	var out Assignment
	g, err := box(key)
	if err != nil || len(request) < g.NonceSize() || len(b) < g.NonceSize()+g.Overhead() {
		return out, errors.New("无效工作台响应")
	}
	n := g.NonceSize()
	data, err := g.Open(nil, b[:n], b[n:], append([]byte("review/reply/v2:"), request[:n]...))
	if err != nil {
		return out, errors.New("工作台响应校验失败")
	}
	err = json.Unmarshal(data, &out)
	return out, err
}
func Open(key string, b []byte) (Submission, []byte, error) {
	var s Submission
	g, err := box(key)
	if err != nil || len(b) < g.NonceSize()+g.Overhead() {
		return s, nil, errors.New("无效提交")
	}
	nonce := b[:g.NonceSize()]
	data, err := g.Open(nil, nonce, b[g.NonceSize():], []byte("review/request/v2"))
	if err != nil {
		return s, nil, err
	}
	now := time.Now().Unix()
	if err = json.Unmarshal(data, &s); err != nil || s.At < now-60 || s.At > now+60 {
		return s, nil, errors.New("提交已过期")
	}
	return s, nonce, nil
}
