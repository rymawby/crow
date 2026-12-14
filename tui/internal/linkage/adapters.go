package linkage

import "errors"

// Capturer is the device-local frontmost-app capture adapter. Tests inject a
// stub so no real application, permission prompt or clipboard is touched.
type Capturer interface {
	CaptureFrontmost() (Reference, error)
}

// Clipboard is the device-local text clipboard adapter.
type Clipboard interface {
	ReadText() (string, error)
	WriteText(text string) error
}

var (
	ErrNoPlugin      = errors.New("no Linkage plugin can capture the frontmost app")
	ErrNoCapturer    = errors.New("frontmost-app capture needs an explicit platform adapter")
	ErrNoClipboard   = errors.New("no clipboard adapter is configured")
	ErrNoLinkageLink = errors.New("the clipboard does not contain a linkage://open?id= URL")
)
