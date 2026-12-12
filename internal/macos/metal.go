//go:build darwin

package macos

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ebitengine/purego/objc"

	"github.com/10166/pingo/internal/core"
)

const (
	mtlPixelFormatRGBA8Unorm uint = 70
	mtlPixelFormatBGRA8Unorm uint = 80

	mtlStorageModeShared      uintptr = 0
	mtlTextureUsageShaderRead uintptr = 1
)

// MetalBridgeImpl implements core.MetalBridge using Metal.framework via purego/objc.
type MetalBridgeImpl struct {
	deviceOnce sync.Once
	device     objc.ID
	deviceErr  error
}

// NewMetalBridge initializes a MetalBridgeImpl backed by the system default MTLDevice.
func NewMetalBridge() (*MetalBridgeImpl, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	m := &MetalBridgeImpl{}
	if _, err := m.getDevice(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *MetalBridgeImpl) getDevice() (objc.ID, error) {
	m.deviceOnce.Do(func() {
		if err := initRuntime(); err != nil {
			m.deviceErr = err
			return
		}
		if mtlCreateSystemDefaultDeviceFn == nil {
			m.deviceErr = errors.New("macos: MTLCreateSystemDefaultDevice unavailable")
			return
		}
		m.device = mtlCreateSystemDefaultDeviceFn()
		if m.device == 0 {
			m.deviceErr = errors.New("macos: MTLCreateSystemDefaultDevice returned nil")
		}
	})
	return m.device, m.deviceErr
}

// BindIOSurfaceTexture zero-copy binds an IOSurfaceRef to an MTLTexture (.bgra8Unorm/.rgba8Unorm,
// .storageModeShared, MTLTextureUsageShaderRead). Caller must release via ReleaseTexture.
func (m *MetalBridgeImpl) BindIOSurfaceTexture(ioSurface uintptr, width, height int, format core.PixelFormat) (uintptr, error) {
	if ioSurface == 0 {
		return 0, errors.New("macos: cannot bind nil IOSurface")
	}
	if width <= 0 || height <= 0 {
		return 0, fmt.Errorf("macos: invalid texture dimensions %dx%d", width, height)
	}
	dev, err := m.getDevice()
	if err != nil {
		return 0, err
	}

	pixelFormat := mtlPixelFormatBGRA8Unorm
	if format == core.PixelFormatRGBA8 {
		pixelFormat = mtlPixelFormatRGBA8Unorm
	}

	var tex objc.ID
	WithAutoreleasePool(func() {
		descCls := class("MTLTextureDescriptor")
		if descCls == 0 {
			err = errors.New("macos: MTLTextureDescriptor class not found")
			return
		}
		desc := msgTexDesc2D(
			descCls,
			sel("texture2DDescriptorWithPixelFormat:width:height:mipmapped:"),
			pixelFormat,
			uint(width),
			uint(height),
			false,
		)
		if desc == 0 {
			err = errors.New("macos: MTLTextureDescriptor returned nil")
			return
		}
		send(desc, "setStorageMode:", mtlStorageModeShared)
		send(desc, "setUsage:", mtlTextureUsageShaderRead)

		tex = msgNewTexIOSurf(
			dev,
			sel("newTextureWithDescriptor:iosurface:plane:"),
			desc,
			ioSurface,
			0,
		)
		if tex == 0 {
			err = errors.New("macos: newTextureWithDescriptor:iosurface:plane: returned nil")
		}
	})
	if err != nil {
		return 0, err
	}
	return uintptr(tex), nil
}

// ReleaseTexture releases a Metal texture previously returned by BindIOSurfaceTexture.
func (m *MetalBridgeImpl) ReleaseTexture(tex uintptr) {
	if tex == 0 {
		return
	}
	releaseObj(objc.ID(tex))
}
