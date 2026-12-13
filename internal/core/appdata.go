package core

import (
	"path/filepath"
	"strings"
)

// AppData describes where a well-known application keeps its own data, and
// how to tell whether the application is still installed. It is a curated
// list: Winnow only ever offers folders named here, never guesses.
type AppData struct {
	Name     string
	Debs     []string // dpkg package names
	Snaps    []string // snap names
	Flatpaks []string // flatpak application ids
	Bins     []string // executables that show the app is still around (manual installs)
	Opt      []string // lower-case folder name prefixes in /opt that show a manual install
	Paths    []string // folders below the home directory
}

// AppDataTable is the list of applications Winnow knows how to look for.
// Deliberately absent: browsers' main profiles that hold your only copy of
// passwords (Firefox), mail (Thunderbird), game saves (Steam) and chat
// history (Signal). Add an application only if its folder can be recreated
// by simply starting it again, or is clearly the user's to discard.
var AppDataTable = []AppData{
	{Name: "Visual Studio Code", Debs: []string{"code", "code-insiders"}, Snaps: []string{"code", "code-insiders"}, Flatpaks: []string{"com.visualstudio.code"}, Bins: []string{"code", "code-insiders"}, Opt: []string{"vscode", "visual-studio-code"}, Paths: []string{".config/Code", ".vscode"}},
	{Name: "Google Chrome", Debs: []string{"google-chrome-stable", "google-chrome-beta"}, Bins: []string{"google-chrome", "google-chrome-stable"}, Paths: []string{".config/google-chrome", ".cache/google-chrome"}},
	{Name: "Chromium", Debs: []string{"chromium", "chromium-browser"}, Snaps: []string{"chromium"}, Flatpaks: []string{"org.chromium.Chromium"}, Bins: []string{"chromium", "chromium-browser"}, Paths: []string{".config/chromium", ".cache/chromium"}},
	{Name: "Brave", Debs: []string{"brave-browser"}, Snaps: []string{"brave"}, Flatpaks: []string{"com.brave.Browser"}, Bins: []string{"brave-browser", "brave"}, Paths: []string{".config/BraveSoftware", ".cache/BraveSoftware"}},
	{Name: "Microsoft Edge", Debs: []string{"microsoft-edge-stable"}, Bins: []string{"microsoft-edge"}, Paths: []string{".config/microsoft-edge", ".cache/microsoft-edge"}},
	{Name: "Slack", Debs: []string{"slack-desktop"}, Snaps: []string{"slack"}, Flatpaks: []string{"com.slack.Slack"}, Bins: []string{"slack"}, Paths: []string{".config/Slack"}},
	{Name: "Discord", Debs: []string{"discord"}, Snaps: []string{"discord"}, Flatpaks: []string{"com.discordapp.Discord"}, Bins: []string{"discord", "Discord"}, Paths: []string{".config/discord"}},
	{Name: "Spotify", Debs: []string{"spotify-client"}, Snaps: []string{"spotify"}, Flatpaks: []string{"com.spotify.Client"}, Bins: []string{"spotify"}, Paths: []string{".config/spotify"}},
	{Name: "Zoom", Debs: []string{"zoom"}, Snaps: []string{"zoom-client"}, Flatpaks: []string{"us.zoom.Zoom"}, Bins: []string{"zoom"}, Paths: []string{".zoom"}},
	{Name: "Postman", Snaps: []string{"postman"}, Flatpaks: []string{"com.getpostman.Postman"}, Bins: []string{"postman", "Postman"}, Paths: []string{".config/Postman"}},
	{Name: "Obsidian", Debs: []string{"obsidian"}, Snaps: []string{"obsidian"}, Flatpaks: []string{"md.obsidian.Obsidian"}, Bins: []string{"obsidian"}, Paths: []string{".config/obsidian"}},
	{Name: "VLC", Debs: []string{"vlc"}, Snaps: []string{"vlc"}, Flatpaks: []string{"org.videolan.VLC"}, Bins: []string{"vlc"}, Paths: []string{".config/vlc"}},
	{Name: "GIMP", Debs: []string{"gimp"}, Snaps: []string{"gimp"}, Flatpaks: []string{"org.gimp.GIMP"}, Bins: []string{"gimp"}, Paths: []string{".config/GIMP"}},
	{Name: "LibreOffice", Debs: []string{"libreoffice-common", "libreoffice-core"}, Snaps: []string{"libreoffice"}, Flatpaks: []string{"org.libreoffice.LibreOffice"}, Bins: []string{"libreoffice", "soffice"}, Paths: []string{".config/libreoffice"}},
	{Name: "Telegram Desktop", Debs: []string{"telegram-desktop"}, Snaps: []string{"telegram-desktop"}, Flatpaks: []string{"org.telegram.desktop"}, Bins: []string{"telegram-desktop", "Telegram"}, Paths: []string{".local/share/TelegramDesktop"}},
	{Name: "MongoDB Compass", Debs: []string{"mongodb-compass", "mongodb-compass-readonly", "mongodb-compass-isolated"}, Bins: []string{"mongodb-compass"}, Paths: []string{".config/MongoDB Compass"}},
	{Name: "DBeaver", Debs: []string{"dbeaver-ce"}, Snaps: []string{"dbeaver-ce"}, Flatpaks: []string{"io.dbeaver.DBeaverCommunity"}, Bins: []string{"dbeaver"}, Paths: []string{".local/share/DBeaverData"}},
	// Only Docker Desktop's own folder: the rest of ~/.docker is Docker CLI
	// configuration and credentials and is never offered.
	{Name: "Docker Desktop", Debs: []string{"docker-desktop"}, Bins: []string{"docker-desktop"}, Paths: []string{".docker/desktop"}},
}

// IsAppDataPath reports whether path is, or is inside, a folder of
// AppDataTable below ~/.config. It exists so the Guard can let exactly those
// folders through its protection of ~/.config and nothing else in it.
func IsAppDataPath(home, path string) bool {
	clean := filepath.Clean(path)
	for _, a := range AppDataTable {
		for _, p := range a.Paths {
			if !strings.HasPrefix(p, ".config/") {
				continue
			}
			base := filepath.Join(home, p)
			if clean == base || strings.HasPrefix(clean, base+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}
