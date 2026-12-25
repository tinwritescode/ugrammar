package app

import (
	"net/url"
	"regexp"

	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

// licenseEndpoint is fixed, so a link can never point the app at another server.
const licenseEndpoint = siteURL + "/api/public/ugrammar/v1"

var licenseKey = regexp.MustCompile(`^ug_[0-9a-fA-F]{64}$`)

// licenseFrom is the key in a ugrammar://connect?key=ug_… link, "" for any other link.
func licenseFrom(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != Name || u.Host != "connect" {
		return ""
	}
	if key := u.Query().Get("key"); licenseKey.MatchString(key) {
		return key
	}
	return ""
}

// OpenLink handles a ugrammar:// link. Any web page can open one, so the user is asked first.
func (a *App) OpenLink(link string) {
	key := licenseFrom(link)
	if key == "" {
		return
	}
	t := a.settings().Strings()
	if !a.Shell.Ask(Dialog{
		Title: t.ConnectTitle, Body: i18n.Fill(t.ConnectBody, "endpoint", licenseEndpoint),
		OK: t.ConnectOk, Cancel: t.Cancel, Warning: true,
	}) {
		return
	}
	// The key first: the old one must never reach the license server.
	if err := a.setAPIKey(key); err != nil {
		a.notify(i18n.Fill(t.KeySaveFailed, "error", err.Error()))
	} else {
		a.updateSettings(settings.Patch{"provider": string(settings.OpenAI), "endpoint": licenseEndpoint, "model": Name})
	}
	a.OpenPanel()
}
