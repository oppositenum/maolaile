package store

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"os"
	"strings"
)

const sealedPrefix = "enc1:"

// UseKey enables protected writes in a dedicated database. Existing legacy
// rows without a prefix remain readable. Never replace a lost key at startup.
func (s *AccountStore) UseKey(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return err
	}
	s.aead, err = cipher.NewGCMWithRandomNonce(block)
	return err
}

func (s *AccountStore) seal(id, field, plain string) string {
	if s.aead == nil || plain == "" {
		return plain
	}
	raw := s.aead.Seal(nil, nil, []byte(plain), []byte(id+"/"+field))
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(raw)
}
func (s *AccountStore) unseal(a *Account) error {
	for field, value := range map[string]*string{"password": &a.Password, "token": &a.Token, "zoneToken": &a.ZoneToken} {
		raw, ok := strings.CutPrefix(*value, sealedPrefix)
		if !ok {
			continue
		}
		if s.aead == nil {
			return errors.New("配置缺少账号密钥")
		}
		data, err := base64.RawStdEncoding.DecodeString(raw)
		if err != nil {
			return errors.New("账号密文格式错误")
		}
		decoded, err := s.aead.Open(nil, nil, data, []byte(a.ID+"/"+field))
		if err != nil {
			return errors.New("无法读取账号，请核对数据库及密钥")
		}
		*value = string(decoded)
	}
	return nil
}
