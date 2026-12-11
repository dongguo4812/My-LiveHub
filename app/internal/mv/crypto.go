package mv

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
)

var (
	weapiIV        = []byte("0102030405060708")
	weapiPresetKey = []byte("0CoJUm6Qyw8W8jud")
	weapiPublicKey = []byte("-----BEGIN PUBLIC KEY-----\nMIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDgtQn2JZ34ZC28NWYpAUd98iZ37BUrX/aKzmFbt7clFSs6sXqHauqKWqdtLkF2KexO40H1YTX8z2lSgBBOAxLsvaklV8k4cBFK9snQXE9/DDaFt6Rr7iVZMldczhC0JNgTz+SHXT6CBHuX3e9SdB1Ua44oncaTWz7OBGLbCiK45wIDAQAB\n-----END PUBLIC KEY-----")
	weapiAlphabet  = []byte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
)

type encryptedForm struct {
	Params    string `json:"params"`
	EncSecKey string `json:"encSecKey"`
}

func encryptWeAPI(data map[string]string) (encryptedForm, error) {
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return encryptedForm{}, fmt.Errorf("generate NetEase request key: %w", err)
	}
	for i := range secret {
		secret[i] = weapiAlphabet[int(secret[i])%len(weapiAlphabet)]
	}
	return encryptWeAPIWithSecret(data, secret)
}

func encryptWeAPIWithSecret(data map[string]string, secret []byte) (encryptedForm, error) {
	if len(secret) != 16 {
		return encryptedForm{}, errors.New("NetEase request key must be 16 bytes")
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return encryptedForm{}, fmt.Errorf("encode NetEase request: %w", err)
	}
	first, err := aesCBCEncrypt(payload, weapiPresetKey, weapiIV)
	if err != nil {
		return encryptedForm{}, err
	}
	firstEncoded := []byte(base64.StdEncoding.EncodeToString(first))
	reversed := append([]byte(nil), secret...)
	for left, right := 0, len(reversed)-1; left < right; left, right = left+1, right-1 {
		reversed[left], reversed[right] = reversed[right], reversed[left]
	}
	second, err := aesCBCEncrypt(firstEncoded, reversed, weapiIV)
	if err != nil {
		return encryptedForm{}, err
	}
	encryptedKey, err := rsaEncryptNoPadding(secret)
	if err != nil {
		return encryptedForm{}, err
	}
	return encryptedForm{
		Params:    base64.StdEncoding.EncodeToString(second),
		EncSecKey: hex.EncodeToString(encryptedKey),
	}, nil
}

func aesCBCEncrypt(plain, key, iv []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("initialize NetEase AES cipher: %w", err)
	}
	padding := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(padding)}, padding)...)
	encrypted := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(encrypted, padded)
	return encrypted, nil
}

func rsaEncryptNoPadding(secret []byte) ([]byte, error) {
	block, _ := pem.Decode(weapiPublicKey)
	if block == nil {
		return nil, errors.New("decode NetEase RSA public key")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse NetEase RSA public key: %w", err)
	}
	publicKey, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("NetEase RSA key has an unexpected type")
	}
	input := make([]byte, 128)
	copy(input[len(input)-len(secret):], secret)
	value := new(big.Int).SetBytes(input)
	encrypted := new(big.Int).Exp(value, big.NewInt(int64(publicKey.E)), publicKey.N)
	output := encrypted.Bytes()
	if len(output) < 128 {
		padded := make([]byte, 128)
		copy(padded[128-len(output):], output)
		output = padded
	}
	return output, nil
}
