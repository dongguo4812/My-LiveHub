package mv

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestWeAPIParamsDecryptWithGeneratedSecret(t *testing.T) {
	secret := []byte("0123456789abcdef")
	payload := map[string]string{"s": "MV", "type": "1004"}
	encrypted, err := encryptWeAPIWithSecret(payload, secret)
	if err != nil { t.Fatal(err) }
	secondCiphertext, err := base64.StdEncoding.DecodeString(encrypted.Params)
	if err != nil { t.Fatal(err) }
	secondPlaintext := decryptCBCForTest(t, secondCiphertext, secret, weapiIV)
	firstCiphertext, err := base64.StdEncoding.DecodeString(string(secondPlaintext))
	if err != nil { t.Fatal(err) }
	firstPlaintext := decryptCBCForTest(t, firstCiphertext, weapiPresetKey, weapiIV)
	var decoded map[string]string
	if err := json.Unmarshal(firstPlaintext, &decoded); err != nil { t.Fatal(err) }
	if decoded["s"] != "MV" || decoded["type"] != "1004" {
		t.Fatalf("unexpected decrypted payload: %#v", decoded)
	}
}

func decryptCBCForTest(t *testing.T, ciphertext, key, iv []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil { t.Fatal(err) }
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		t.Fatalf("invalid AES ciphertext length: %d", len(ciphertext))
	}
	plaintext := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plaintext, ciphertext)
	padding := int(plaintext[len(plaintext)-1])
	if padding < 1 || padding > aes.BlockSize || padding > len(plaintext) {
		t.Fatal("invalid PKCS7 padding")
	}
	for _, value := range plaintext[len(plaintext)-padding:] {
		if int(value) != padding { t.Fatal("invalid PKCS7 padding bytes") }
	}
	return bytes.Clone(plaintext[:len(plaintext)-padding])
}
