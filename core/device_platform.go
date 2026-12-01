package core

// DevicePlatform identifies the host application, independently of its OS and
// network Platform. It is display metadata, not a transport capability.
type DevicePlatform string

const (
	DevicePlatformCLI       DevicePlatform = "cli"
	DevicePlatformDesktop   DevicePlatform = "desktop"
	DevicePlatformMinecraft DevicePlatform = "Minecraft"
	DevicePlatformPhone     DevicePlatform = "phone"
	DevicePlatformWear      DevicePlatform = "wear"
)

func (p DevicePlatform) Valid() bool {
	switch p {
	case DevicePlatformCLI, DevicePlatformDesktop, DevicePlatformMinecraft, DevicePlatformPhone, DevicePlatformWear:
		return true
	default:
		return false
	}
}
