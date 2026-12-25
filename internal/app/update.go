package app

import (
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
)

// installUpdate puts a newer release in the app's place, to run from the next launch. installed is "" when
// there was none; found is called before a download.
func (a *App) installUpdate(found func()) (installed string, err error) {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	a.mu.Lock()
	done := a.updated
	a.mu.Unlock()
	if done != "" {
		return done, nil // the panel already asks for a restart
	}
	r, err := a.Updater.Check(a.ctx)
	if err != nil || r == nil {
		return "", err
	}
	found()
	if err := a.Updater.Install(a.ctx, *r); err != nil {
		return "", err
	}
	a.mu.Lock()
	a.updated = r.Version
	a.mu.Unlock()
	a.Log("update installed " + r.Version)
	a.notify(i18n.Fill(a.settings().Strings().UpdateInstalled, "version", r.Version))
	a.refreshMenuBar()
	return r.Version, nil
}

func (a *App) pollUpdate() {
	if _, err := a.installUpdate(func() {}); err != nil {
		a.Log("update failed: " + err.Error())
	}
}

func (a *App) setUpdateNote(n ipc.UpdateNote) {
	a.mu.Lock()
	a.updateNote = n
	a.mu.Unlock()
	a.refreshMenuBar()
}

// checkUpdateNow is the panel's button: the same install, with its progress shown.
func (a *App) checkUpdateNow() {
	if a.Updater == nil {
		a.setUpdateNote(ipc.UpdateUnsupported)
		return
	}
	a.setUpdateNote(ipc.UpdateChecking)
	installed, err := a.installUpdate(func() { a.setUpdateNote(ipc.UpdateDownloading) })
	switch {
	case err != nil:
		a.Log("update failed: " + err.Error())
		a.setUpdateNote(ipc.UpdateFailed)
	case installed == "":
		a.setUpdateNote(ipc.UpToDate)
	default:
		a.setUpdateNote("")
	}
}
