//go:build !windows

package notify

import "github.com/gen2brain/beeep"

func init() {
	// The name shown on the popup on Linux, and the group that a new
	// popup replaces on macOS. beeep's default is "DefaultAppName".
	beeep.AppName = "wa"
}

// push hands the popup to beeep, which passes the text to the system as
// data: a D-Bus message, or notify-send or kdialog arguments, on Linux
// and the BSDs; terminal-notifier arguments, or a quoted AppleScript
// string, on macOS.
func push(title, body string) error {
	return beeep.Notify(title, body, "")
}
