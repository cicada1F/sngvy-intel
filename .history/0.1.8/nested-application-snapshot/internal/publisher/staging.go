package publisher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type Asset struct {
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	Description string    `json:"description"`
	Source      string    `json:"source"`
	GeneratedAt time.Time `json:"generated_at"`
	Status      string    `json:"status"`
}
type Publisher struct{ Dir string }

func (p Publisher) Write(asset Asset) (string, error) {
	if asset.Name == "" || asset.Type == "" {
		return "", fmt.Errorf("asset name and type are required")
	}
	if err := os.MkdirAll(p.Dir, 0750); err != nil {
		return "", err
	}
	asset.GeneratedAt = time.Now().UTC()
	asset.Status = "staging-only"
	b, e := json.MarshalIndent(asset, "", "  ")
	if e != nil {
		return "", e
	}
	name := filepath.Base(asset.Name) + ".json"
	path := filepath.Join(p.Dir, name)
	tmp := path + ".tmp"
	if e = os.WriteFile(tmp, b, 0640); e != nil {
		return "", e
	}
	if e = os.Rename(tmp, path); e != nil {
		return "", e
	}
	return path, nil
}
