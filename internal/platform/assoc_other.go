//go:build !windows

package platform

// AssocRegistration 在非 Windows 上的占位定义（本项目只面向 Windows）。
type AssocRegistration struct {
	ProgID      string
	Extensions  []string
	DisplayName string
}

// ExeIsGUI 在非 Windows 上占位返回 true。
func ExeIsGUI(exePath string) (bool, error) { return true, nil }

// RegistrationMarker 在非 Windows 上占位返回空。
func RegistrationMarker() string { return "" }

// RegistrationOptedOut 在非 Windows 上占位返回 false。
func RegistrationOptedOut() bool { return false }

// AutoRegistrationDone 在非 Windows 上占位返回 true（不做自动注册）。
func AutoRegistrationDone(exePath string) bool { return true }

// RegistrationHealthy 在非 Windows 上占位返回 true。
func RegistrationHealthy(tools []AssocRegistration) bool { return true }

// RepairAssociations 在非 Windows 上只是占位。
func RepairAssociations(tools []AssocRegistration) error { return nil }

// RegisterAssociations 在非 Windows 上只是占位。
func RegisterAssociations(tools []AssocRegistration) (map[string]string, error) {
	return map[string]string{}, nil
}

// AssocStatus 在非 Windows 上的占位定义（本项目只面向 Windows）。
type AssocStatus struct {
	DefaultProgID string
	SystemDefault string
	HasUserChoice bool
	UserChoiceID  string
}

// QueryAssocStatus 在非 Windows 上只是占位。
func QueryAssocStatus(exts []string) map[string]AssocStatus {
	out := map[string]AssocStatus{}
	for _, e := range exts {
		out[e] = AssocStatus{}
	}
	return out
}

// IsOurDefault 在非 Windows 上只是占位。
func IsOurDefault(st AssocStatus, progID string) bool { return false }

// SetDefaultAssociations 在非 Windows 上只是占位。
func SetDefaultAssociations(progID string, exts []string) []string { return nil }

// OpenDefaultApps 在非 Windows 上只是占位。
func OpenDefaultApps() error { return nil }

// OpenFileTypeSettings 在非 Windows 上只是占位。
func OpenFileTypeSettings(ext string) error { return nil }

// UnregisterTool 在非 Windows 上只是占位。
func UnregisterTool(progID string, extensions []string, backups map[string]string) error { return nil }

// RestoreDefault 在非 Windows 上只是占位。
func RestoreDefault(ext, progID, previous string) error { return nil }
