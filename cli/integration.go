package cli

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/floatpane/matcha/assets"
)

//go:embed macos_handler.swift
var macosHandlerSwift string

// SetupMailto registers matcha as the default handler for mailto: links,
// printing progress to stdout.
func SetupMailto() error {
	return SetupMailtoTo(os.Stdout)
}

// SetupMailtoTo is SetupMailto with its progress output written to w. Use it
// (e.g. with io.Discard) while the TUI owns the terminal.
func SetupMailtoTo(w io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("could not find executable: %w", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return fmt.Errorf("could not resolve absolute path: %w", err)
	}

	switch runtime.GOOS {
	case "linux":
		return setupMailtoLinux(w, exe)
	case "darwin":
		return setupMailtoDarwin(w, exe)
	default:
		return fmt.Errorf("unsupported operating system: %s", runtime.GOOS)
	}
}

// SetupProtocolHandler registers matcha as the handler for the matcha: URL scheme
// (used for matcha:install:<slug> deep links from the marketplace website),
// printing progress to stdout.
func SetupProtocolHandler() error {
	return SetupProtocolHandlerTo(os.Stdout)
}

// SetupProtocolHandlerTo is SetupProtocolHandler with its progress output
// written to w. Use it (e.g. with io.Discard) while the TUI owns the terminal.
func SetupProtocolHandlerTo(w io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("could not find executable: %w", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return fmt.Errorf("could not resolve absolute path: %w", err)
	}

	switch runtime.GOOS {
	case "linux":
		return setupProtocolLinux(w, exe)
	case "darwin":
		return setupProtocolDarwin(w, exe)
	default:
		return fmt.Errorf("unsupported operating system: %s", runtime.GOOS)
	}
}

// Keep a package manager's stable PATH entry across upgrades. On Linux
// os.Executable resolves the symlink to a version-specific binary.
func linuxHandlerExecutable(exe string) string {
	path, err := exec.LookPath("matcha")
	if err != nil || !filepath.IsAbs(path) {
		return exe
	}
	// The desktop entry uses an unquoted Exec token. Avoid reserved
	// characters, field codes and argument separators in a PATH entry.
	if strings.ContainsAny(path, " \t\r\n\"'\\><~|&;$*?#()`%=") {
		return exe
	}
	current, err := os.Stat(exe)
	if err != nil {
		return exe
	}
	candidate, err := os.Stat(path)
	if err != nil || !os.SameFile(current, candidate) {
		return exe
	}
	return path
}

func setupMailtoLinux(w io.Writer, exe string) error {
	exe = linuxHandlerExecutable(exe)
	desktopContent := fmt.Sprintf(`[Desktop Entry]
Name=Matcha Email
Comment=Terminal-based email client
Exec=%s %%u
Terminal=true
Type=Application
Icon=matcha
Categories=Network;Email;
MimeType=x-scheme-handler/mailto;
`, exe)

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	iconsDir := filepath.Join(home, ".local", "share", "icons", "hicolor", "512x512", "apps")
	if err := os.MkdirAll(iconsDir, 0750); err == nil {
		iconFile := filepath.Join(iconsDir, "matcha.png")
		_ = os.WriteFile(iconFile, assets.Logo, 0644)
		_ = exec.Command("gtk-update-icon-cache", filepath.Join(home, ".local", "share", "icons", "hicolor")).Run() //nolint:noctx
	}

	appsDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(appsDir, 0750); err != nil {
		return err
	}

	desktopFile := filepath.Join(appsDir, "matcha.desktop")
	if err := os.WriteFile(desktopFile, []byte(desktopContent), 0644); err != nil {
		return err
	}

	// Update desktop database (ignore error if command doesn't exist)
	_ = exec.Command("update-desktop-database", appsDir).Run() //nolint:noctx

	// Try to set xdg-mime default
	cmd := exec.Command("xdg-mime", "default", "matcha.desktop", "x-scheme-handler/mailto") //nolint:noctx
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to run xdg-mime: %w", err)
	}

	_, _ = fmt.Fprintf(w, "Successfully registered %s as default mail handler on Linux\n", exe)
	return nil
}

func setupMailtoDarwin(w io.Writer, exe string) error {
	// For macOS, we need to create a tiny AppleScript/Swift app bundle to handle the URL event,
	// because standard terminal programs can't easily register as URL handlers without an app bundle.

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	appDir := filepath.Join(home, "Applications", "MatchaMail.app")
	// Cleanup old version to avoid conflicts
	os.RemoveAll(appDir) //nolint:errcheck,gosec

	contentsDir := filepath.Join(appDir, "Contents")
	macosDir := filepath.Join(contentsDir, "MacOS")
	resourcesDir := filepath.Join(contentsDir, "Resources")

	if err := os.MkdirAll(macosDir, 0750); err != nil {
		return err
	}
	if err := os.MkdirAll(resourcesDir, 0750); err != nil {
		return err
	}

	// Generate .icns from embedded logo
	tmpLogo := filepath.Join(os.TempDir(), "matcha_logo.png")
	if err := os.WriteFile(tmpLogo, assets.Logo, 0644); err == nil {
		icnsPath := filepath.Join(resourcesDir, "MatchaMail.icns")
		_ = exec.Command("sips", "-s", "format", "icns", tmpLogo, "--out", icnsPath).Run() //nolint:noctx
		os.Remove(tmpLogo)                                                                 //nolint:errcheck,gosec
	}

	infoPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key>
	<string>MatchaMail</string>
	<key>CFBundleIconFile</key>
	<string>MatchaMail.icns</string>
	<key>CFBundleIdentifier</key>
	<string>com.floatpane.matcha.mailto-handler</string>
	<key>CFBundleName</key>
	<string>MatchaMail</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>1.1</string>
	<key>CFBundleVersion</key>
	<string>1</string>
	<key>LSUIElement</key>
	<true/>
	<key>CFBundleURLTypes</key>
	<array>
		<dict>
			<key>CFBundleURLName</key>
			<string>Email Address</string>
			<key>CFBundleURLSchemes</key>
			<array>
				<string>mailto</string>
			</array>
			<key>LSHandlerRank</key>
			<string>Owner</string>
		</dict>
	</array>
</dict>
</plist>
`
	if err := os.WriteFile(filepath.Join(contentsDir, "Info.plist"), []byte(infoPlist), 0644); err != nil {
		return err
	}

	// Swift source code to handle URL event and launch Terminal.app running matcha
	swiftCode := strings.ReplaceAll(macosHandlerSwift, "{{MATCHA_PATH}}", exe)

	tmpSwiftFile := filepath.Join(os.TempDir(), "matcha_handler.swift")
	if err := os.WriteFile(tmpSwiftFile, []byte(swiftCode), 0644); err != nil {
		return err
	}
	defer os.Remove(tmpSwiftFile) //nolint:errcheck

	exeDest := filepath.Join(macosDir, "MatchaMail")

	// Compile the Swift file
	cmd := exec.Command("swiftc", "-O", tmpSwiftFile, "-o", exeDest) //nolint:noctx
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to compile Swift handler app: %w", err)
	}

	// Register the application
	lsregister := "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/LaunchServices.framework/Versions/A/Support/lsregister"
	_ = exec.Command(lsregister, "-f", appDir).Run() //nolint:noctx

	// Set as default handler
	// macOS does not provide a straightforward CLI to change default handler without 3rd party tools (like duti).
	// We'll instruct the user on how to do it or try our best.
	// Actually, starting from macOS 12, there's no native Apple command for it. But registering it usually makes it show up in Apple Mail -> Preferences -> Default email reader.

	_, _ = fmt.Fprintf(w, "Successfully created %s.\n", appDir)
	_, _ = fmt.Fprintln(w, "To complete the setup on macOS:")
	_, _ = fmt.Fprintln(w, "1. Open Apple Mail.")
	_, _ = fmt.Fprintln(w, "2. Go to Mail -> Settings (or Preferences) -> General.")
	_, _ = fmt.Fprintln(w, "3. Select 'MatchaMail.app' from the 'Default email reader' dropdown.")

	return nil
}

func setupProtocolLinux(w io.Writer, exe string) error {
	exe = linuxHandlerExecutable(exe)
	desktopContent := fmt.Sprintf(`[Desktop Entry]
Name=Matcha
Comment=Terminal-based email client
Exec=%s %%u
Terminal=true
Type=Application
Icon=matcha
Categories=Network;Email;
MimeType=x-scheme-handler/matcha;
`, exe)

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	appsDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(appsDir, 0750); err != nil {
		return err
	}

	desktopFile := filepath.Join(appsDir, "matcha-protocol.desktop")
	if err := os.WriteFile(desktopFile, []byte(desktopContent), 0644); err != nil {
		return err
	}

	_ = exec.Command("update-desktop-database", appsDir).Run() //nolint:noctx

	cmd := exec.Command("xdg-mime", "default", "matcha-protocol.desktop", "x-scheme-handler/matcha") //nolint:noctx
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to run xdg-mime: %w", err)
	}

	_, _ = fmt.Fprintf(w, "Successfully registered %s as handler for matcha: URLs\n", exe)
	return nil
}

func setupProtocolDarwin(w io.Writer, exe string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	appDir := filepath.Join(home, "Applications", "MatchaProtocol.app")
	os.RemoveAll(appDir) //nolint:errcheck,gosec

	contentsDir := filepath.Join(appDir, "Contents")
	macosDir := filepath.Join(contentsDir, "MacOS")
	resourcesDir := filepath.Join(contentsDir, "Resources")

	if err := os.MkdirAll(macosDir, 0750); err != nil {
		return err
	}
	if err := os.MkdirAll(resourcesDir, 0750); err != nil {
		return err
	}

	tmpLogo := filepath.Join(os.TempDir(), "matcha_logo_protocol.png")
	if err := os.WriteFile(tmpLogo, assets.Logo, 0644); err == nil {
		icnsPath := filepath.Join(resourcesDir, "MatchaProtocol.icns")
		_ = exec.Command("sips", "-s", "format", "icns", tmpLogo, "--out", icnsPath).Run() //nolint:noctx
		os.Remove(tmpLogo)                                                                 //nolint:errcheck,gosec
	}

	infoPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key>
	<string>MatchaProtocol</string>
	<key>CFBundleIconFile</key>
	<string>MatchaProtocol.icns</string>
	<key>CFBundleIdentifier</key>
	<string>com.floatpane.matcha.protocol-handler</string>
	<key>CFBundleName</key>
	<string>MatchaProtocol</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>1.0</string>
	<key>CFBundleVersion</key>
	<string>1</string>
	<key>LSUIElement</key>
	<true/>
	<key>CFBundleURLTypes</key>
	<array>
		<dict>
			<key>CFBundleURLName</key>
			<string>Matcha Protocol</string>
			<key>CFBundleURLSchemes</key>
			<array>
				<string>matcha</string>
			</array>
			<key>LSHandlerRank</key>
			<string>Owner</string>
		</dict>
	</array>
</dict>
</plist>`
	if err := os.WriteFile(filepath.Join(contentsDir, "Info.plist"), []byte(infoPlist), 0644); err != nil {
		return err
	}

	swiftCode := strings.ReplaceAll(macosHandlerSwift, "{{MATCHA_PATH}}", exe)

	tmpSwiftFile := filepath.Join(os.TempDir(), "matcha_protocol_handler.swift")
	if err := os.WriteFile(tmpSwiftFile, []byte(swiftCode), 0644); err != nil {
		return err
	}
	defer os.Remove(tmpSwiftFile) //nolint:errcheck

	exeDest := filepath.Join(macosDir, "MatchaProtocol")

	cmd := exec.Command("swiftc", "-O", tmpSwiftFile, "-o", exeDest) //nolint:noctx
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to compile Swift handler app: %w", err)
	}

	lsregister := "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/LaunchServices.framework/Versions/A/Support/lsregister"
	_ = exec.Command(lsregister, "-f", appDir).Run() //nolint:noctx

	_, _ = fmt.Fprintf(w, "Successfully registered matcha: protocol handler at %s\n", appDir)
	return nil
}
