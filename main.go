package main

import (
	"context"
	"embed"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"crossplay-server/internal/server"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed frontend
var frontend embed.FS

var version = "" // set at build time in releases

// Set at build time (-ldflags -X) to test next to a running server.
var (
	dir         = ""
	javaPort    = "25565"
	bedrockPort = "19132"
)

type App struct {
	ctx    context.Context
	server *server.Server
	task   sync.Mutex // one install, start, backup or restore at a time

	newVersion atomic.Value // string

	closing sync.Once
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.server.OnLine = func(line string) { runtime.EventsEmit(ctx, "line", line) }
	a.server.OnLive = func() { runtime.EventsEmit(ctx, "live", a.server.Live()) }
	a.server.OnHint = func(text string) { runtime.EventsEmit(ctx, "hint", text) }
	a.server.OnReady = func() { runtime.EventsEmit(ctx, "ready") }
	a.server.OnStop = func(err error) {
		text := ""
		if err != nil {
			text = err.Error()
		}
		runtime.EventsEmit(ctx, "stopped", text)
	}
	go a.autoBackups()
}

func (a *App) autoBackups() {
	for range time.Tick(10 * time.Second) {
		if !a.server.AutoBackupDue() || !a.task.TryLock() {
			continue
		}
		err := a.server.RunAutoBackup()
		a.task.Unlock()
		runtime.EventsEmit(a.ctx, "backed-up")
		if err != nil {
			runtime.EventsEmit(a.ctx, "hint", "The automatic backup failed and will be tried again in 5 minutes: "+err.Error())
			time.Sleep(5 * time.Minute)
		}
	}
}

func (a *App) SetAutoBackup(settings server.AutoBackup) error {
	return a.server.SetAutoBackup(settings)
}

var errBusy = errors.New("wait for the current task to finish")

type Status struct {
	server.Status
	AppVersion    string `json:"appVersion"`
	NewAppVersion string `json:"newAppVersion"`
}

func (a *App) Status() Status {
	found, _ := a.newVersion.Load().(string)
	return Status{a.server.Status(), version, found}
}

func (a *App) CheckUpdate() (string, error) {
	found, err := server.NewAppVersion(version)
	if err != nil {
		return "", err
	}
	a.newVersion.Store(found)
	if found == "" {
		return "This is the latest version of the app.", nil
	}
	return "Version " + found + " of the app is available.", nil
}

// Install only runs from the button of each item: that click is the user's approval.
func (a *App) Install(item string) (string, error) {
	if !a.task.TryLock() {
		return "", errBusy
	}
	defer a.task.Unlock()
	switch item {
	case "server":
		return a.server.Install(false)
	case "beta":
		return a.server.Install(true)
	case "check":
		return a.CheckUpdate()
	case "app":
		if err := a.server.UpdateApp(); err != nil {
			return "", err
		}
		runtime.Quit(a.ctx)
		return "", nil
	case "java":
		return "", a.server.InstallJava()
	case "tailscale":
		return "", a.server.InstallTailscale()
	case "signin":
		return "", a.server.SignInTailscale(func(link string) { runtime.BrowserOpenURL(a.ctx, link) })
	}
	return "", errors.New("unknown item: " + item)
}

func (a *App) Start(o server.StartOptions) error {
	if !a.task.TryLock() {
		return errBusy
	}
	defer a.task.Unlock()
	return a.server.Start(o)
}

func (a *App) Backup() (string, error) {
	if !a.task.TryLock() {
		return "", errBusy
	}
	defer a.task.Unlock()
	return a.server.Backup()
}

func (a *App) Restore(name string) (string, error) {
	if !a.task.TryLock() {
		return "", errBusy
	}
	defer a.task.Unlock()
	return a.server.Restore(name)
}

func (a *App) Send(text string) error { return a.server.Send(text) }

func (a *App) Stop() { a.server.Stop() }

func main() {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatal(err)
		}
		dir = filepath.Join(home, "crossplay-server")
	}
	app := &App{server: &server.Server{Dir: dir, JavaPort: javaPort, BedrockPort: bedrockPort, Memory: "4G"}}
	err := wails.Run(&options.App{
		Title:            "Crossplay Server",
		Width:            900,
		Height:           760,
		MinWidth:         520,
		MinHeight:        480,
		BackgroundColour: options.NewRGB(24, 24, 24),
		AssetServer:      &assetserver.Options{Assets: frontend},
		OnStartup:        app.startup,
		OnBeforeClose: func(ctx context.Context) bool {
			if !app.server.Running() {
				return false
			}
			// Keep the window until the world is saved: without it nobody sees that the server is still on.
			runtime.EventsEmit(ctx, "closing")
			app.closing.Do(func() {
				go func() {
					app.server.Stop()
					runtime.Quit(ctx)
				}()
			})
			return true
		},
		OnShutdown: func(context.Context) { app.server.Stop() }, // closing the window saves the world
		// Two windows on the same folder would update or restore files that the other one's server is using.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "crossplay-server-" + javaPort,
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				if app.ctx == nil { // still opening
					return
				}
				if runtime.WindowIsMinimised(app.ctx) {
					runtime.WindowUnminimise(app.ctx)
				}
				runtime.WindowShow(app.ctx)
			},
		},
		Bind: []any{app},
	})
	if err != nil {
		log.Fatal(err)
	}
}
