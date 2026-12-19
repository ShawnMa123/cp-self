//go:build windows

package clipboard

import (
	"sync"

	"cp-self/internal/win32"
)

// Registered Win32 clipboard format IDs.
type FormatIDs struct {
	PNG                 uint32
	HTML                uint32
	RTF                 uint32
	ExcludeMonitor      uint32
	CanIncludeInHistory uint32
	ViewerIgnore        uint32
	ConcealedType       uint32
	SelfIgnore          uint32
}

var (
	formatsOnce sync.Once
	formats     FormatIDs
)

// Formats returns lazily registered custom Win32 clipboard format IDs.
func Formats() FormatIDs {
	formatsOnce.Do(func() {
		formats = FormatIDs{
			PNG:                 win32.RegisterClipboardFormat("PNG"),
			HTML:                win32.RegisterClipboardFormat("HTML Format"),
			RTF:                 win32.RegisterClipboardFormat("Rich Text Format"),
			ExcludeMonitor:      win32.RegisterClipboardFormat("ExcludeClipboardContentFromMonitorProcessing"),
			CanIncludeInHistory: win32.RegisterClipboardFormat("CanIncludeInClipboardHistory"),
			ViewerIgnore:        win32.RegisterClipboardFormat("Clipboard Viewer Ignore"),
			ConcealedType:       win32.RegisterClipboardFormat("org.nspasteboard.ConcealedType"),
			SelfIgnore:          win32.RegisterClipboardFormat("CpSelfIgnoreFormat"),
		}
	})
	return formats
}
