// Package brand exposes the parts of branding/brand.yaml the server needs. `pnpm brand` writes
// brand.generated.json next to this file; it is embedded in the binary.
package brand

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed brand.generated.json
var raw []byte

type values struct {
	Name          string `json:"name"`
	EmailFromName string `json:"email_from_name"`
}

var v = func() values {
	var out values
	_ = json.Unmarshal(raw, &out) // a broken file only means no names: emails still go out
	out.Name = strings.TrimSpace(out.Name)
	out.EmailFromName = strings.TrimSpace(out.EmailFromName)
	return out
}()

// Name is the product name.
func Name() string { return v.Name }

// EmailFromName is the display name in the From header of emails ("" = address only).
func EmailFromName() string { return v.EmailFromName }
