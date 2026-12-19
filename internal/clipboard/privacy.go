package clipboard

import "encoding/binary"

// PrivacySignals summarizes standard OS and password-manager privacy markers
// found on the clipboard during a capture event.
type PrivacySignals struct {
	HasSelfIgnore          bool
	HasExcludeMonitor      bool
	HasCanIncludeInHistory bool
	CanIncludeRaw          []byte
	HasViewerIgnore        bool
	HasConcealedType       bool
}

// ShouldIgnoreByPrivacy returns true if any standard privacy or anti-loop marker
// instructs clipboard managers not to persist the current clipboard payload.
func ShouldIgnoreByPrivacy(sig PrivacySignals) bool {
	if sig.HasSelfIgnore || sig.HasExcludeMonitor || sig.HasViewerIgnore || sig.HasConcealedType {
		return true
	}
	if sig.HasCanIncludeInHistory && len(sig.CanIncludeRaw) >= 4 {
		if binary.LittleEndian.Uint32(sig.CanIncludeRaw[:4]) == 0 {
			return true
		}
	}
	return false
}
