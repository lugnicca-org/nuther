package screenshot

import (
	"errors"
	"time"
)

// ScreenshotTimeout is the maximum time to wait for screenshot subprocess commands
const ScreenshotTimeout = 10 * time.Second

// ErrUnsupportedPlatform is returned when the platform is not supported
var ErrUnsupportedPlatform = errors.New("unsupported platform for clipboard operation")

// ErrClipboardFailed is returned when clipboard operation fails
var ErrClipboardFailed = errors.New("clipboard operation failed")
