package mv

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type DPAPICredentialStore struct {
	path string
}

func NewDPAPICredentialStoreAt(secureDir string) (*DPAPICredentialStore, error) {
	if secureDir == "" {
		return nil, errors.New("MV secure credential directory is unavailable")
	}
	return &DPAPICredentialStore{path: filepath.Join(secureDir, "netease-mv-auth.dat")}, nil
}

func (s *DPAPICredentialStore) Save(data []byte) error {
	if s == nil || s.path == "" {
		return errors.New("MV credential store path is unavailable")
	}
	if len(data) == 0 {
		return errors.New("cannot save empty MV credentials")
	}
	protected, err := protectCredential(data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create MV secure directory: %w", err)
	}
	if err := writeAtomically(s.path, protected); err != nil {
		return fmt.Errorf("write protected MV credentials: %w", err)
	}
	return nil
}

func (s *DPAPICredentialStore) Load() ([]byte, error) {
	if s == nil || s.path == "" {
		return nil, errors.New("MV credential store path is unavailable")
	}
	protected, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrCredentialNotFound
	}
	if err != nil {
		return nil, err
	}
	return unprotectCredential(protected)
}

func (s *DPAPICredentialStore) Delete() error {
	if s == nil || s.path == "" {
		return errors.New("MV credential store path is unavailable")
	}
	err := os.Remove(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrCredentialNotFound
	}
	return err
}
