package kernels

import (
	"encoding/base64"

	"github.com/apv022/crimson/internal/safepath"
)

func dataURI(root, rel string, limit int64) (string, error) {
	p, err := safepath.Resolve(root, rel, false)
	if err != nil {
		return "", err
	}
	b, err := safepath.ReadRegular(p, limit)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b), nil
}
