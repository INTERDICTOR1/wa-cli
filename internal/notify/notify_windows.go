//go:build windows

package notify

import (
	"fmt"
	"sync"

	"git.sr.ht/~jackmordaunt/go-toast/wintoast"
)

// appID is the name Windows shows on wa's toasts and lists under
// Settings › System › Notifications. Windows doesn't allow spaces in it.
const appID = "wa"

// pushMu keeps toasts one at a time: wintoast records the app ID in a
// variable that it reads without a lock.
var pushMu sync.Mutex

// push shows a Windows toast through the Windows Runtime's COM interface.
//
// It must never use go-toast's PowerShell route (toast.Notification.Push,
// which beeep calls, or the wintoast.PowershellFallback and
// PreferPowershell options). That route pastes the toast XML into a
// PowerShell script and runs it, and go-toast puts the text in CDATA
// without escaping it, so a message or push name containing "]]>" made
// the XML fail on the COM route and then ran any $(...) it carried as a
// command. If COM fails, the toast is lost and the error says why.
func push(title, body string) error {
	pushMu.Lock()
	defer pushMu.Unlock()
	if err := wintoast.SetAppData(wintoast.AppData{AppID: appID}); err != nil {
		return fmt.Errorf("registering wa for notifications: %w", err)
	}
	return wintoast.Push(toastXML(title, body))
}
