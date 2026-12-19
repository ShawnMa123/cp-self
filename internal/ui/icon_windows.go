//go:build windows

package ui

import (
	_ "embed"
	"sync"

	"cp-self/internal/win32"
)

//go:embed assets/puppy.ico
var appIconICO []byte

var (
	appIconsOnce sync.Once
	cachedBigIco uintptr
	cachedSmIco  uintptr
)

func getAppIcons() (bigIcon, smallIcon uintptr) {
	appIconsOnce.Do(func() {
		bigPx := win32.GetSystemMetrics(win32.SM_CXICON)
		if bigPx <= 0 {
			bigPx = 32
		}
		smPx := win32.GetSystemMetrics(win32.SM_CXSMICON)
		if smPx <= 0 {
			smPx = 16
		}
		cachedBigIco = win32.CreateIconFromICO(appIconICO, bigPx)
		cachedSmIco = win32.CreateIconFromICO(appIconICO, smPx)
		if cachedBigIco == 0 {
			cachedBigIco = win32.LoadIcon(win32.IDI_APPLICATION)
		}
		if cachedSmIco == 0 {
			cachedSmIco = cachedBigIco
		}
	})
	return cachedBigIco, cachedSmIco
}
