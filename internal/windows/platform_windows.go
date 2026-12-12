//go:build windows

package windows

import (
	"context"

	"github.com/10166/pingo/internal/platform"
)

// NewPlatform shares an immutable monitor snapshot across the native bridges.
func NewPlatform() (*platform.Platform, error) {
	d := &desktop{}
	if err := d.RefreshDisplays(context.Background()); err != nil {
		return nil, err
	}
	return &platform.Platform{Capturer: d, Inspector: d, WindowLevel: d, LoginItem: loginItem{}, OCR: platform.NewStub().OCR}, nil
}
