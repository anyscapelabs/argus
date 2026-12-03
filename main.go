package main

import (
	"context"
	"embed"
	"fmt"

	"log"
	"os"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	notifications "github.com/wailsapp/wails/v3/pkg/services/notifications"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"

	serviceaccount "github.com/anyscapelabs/argus/Services/Account"
	serviceartifacts "github.com/anyscapelabs/argus/Services/Artifacts"
	"github.com/anyscapelabs/argus/Services/Briefing"
	servicebrowser "github.com/anyscapelabs/argus/Services/Browser"
	servicecatalog "github.com/anyscapelabs/argus/Services/Catalog"
	servicechat "github.com/anyscapelabs/argus/Services/Chat"
	servicecode "github.com/anyscapelabs/argus/Services/Code"
	serviceinbox "github.com/anyscapelabs/argus/Services/Inbox"
	serviceintegrations "github.com/anyscapelabs/argus/Services/Integrations"
	"github.com/anyscapelabs/argus/Services/Learning"
	servicemcp "github.com/anyscapelabs/argus/Services/MCP"
	servicemcpconnect "github.com/anyscapelabs/argus/Services/MCPConnect"
	servicemodels "github.com/anyscapelabs/argus/Services/Models"
	messagealerts "github.com/anyscapelabs/argus/Services/Notifications"
	serviceorganizer "github.com/anyscapelabs/argus/Services/Organizer"
	servicepermission "github.com/anyscapelabs/argus/Services/Permission"
	servicepreferences "github.com/anyscapelabs/argus/Services/Preferences"
	serviceproactive "github.com/anyscapelabs/argus/Services/Proactive"
	serviceprovider "github.com/anyscapelabs/argus/Services/Provider"
	"github.com/anyscapelabs/argus/Services/Responsibility"
	serviceroutines "github.com/anyscapelabs/argus/Services/Routines"
	servicescheduler "github.com/anyscapelabs/argus/Services/Scheduler"
	"github.com/anyscapelabs/argus/Services/Scheduler/spec"
	"github.com/anyscapelabs/argus/Services/Shared"
	serviceskills "github.com/anyscapelabs/argus/Services/Skills"
	servicestartup "github.com/anyscapelabs/argus/Services/Startup"
	serviceupdater "github.com/anyscapelabs/argus/Services/Updater"
	serviceuploads "github.com/anyscapelabs/argus/Services/Uploads"

	"github.com/anyscapelabs/argus/Env"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed frontend/public/appicon.png
var appIcon []byte

func init() {
	application.RegisterEvent[string]("time")
}

// Native alerts use the same persisted message the chat displays.
type systemNotifier struct {
	service *notifications.NotificationService
}

func (n systemNotifier) Authorize() error {
	allowed, err := n.service.CheckNotificationAuthorization()
	if err != nil {
		return err
	}
	if allowed {
		return nil
	}
	allowed, err = n.service.RequestNotificationAuthorization()
	if err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("notification permission was denied")
	}
	return nil
}

func (n systemNotifier) Send(a messagealerts.Alert) error {
	return n.service.SendNotification(notifications.NotificationOptions{ID: a.ID, Title: a.Title, Body: a.Body, Sound: &notifications.NotificationSound{Silent: a.Silent}})
}

func main() {
	// Load local configuration once, before any service reads the environment.
	Env.Load()

	// Force the Linux build onto the X11 backend instead of Wayland. GTK/webkit
	// honour these before the first window is created, so set them up front.
	if os.Getenv("GDK_BACKEND") == "" {
		os.Setenv("GDK_BACKEND", "x11")
	}
	os.Setenv("XDG_SESSION_TYPE", "x11")
	os.Unsetenv("WAYLAND_DISPLAY")

	core := Shared.NewCore()
	account := &serviceaccount.Service{Core: core}
	providers := &serviceprovider.Service{Core: core}
	models := &servicemodels.Service{Core: core}
	catalog := &servicecatalog.Service{Core: core}
	permissions := &servicepermission.Service{Core: core}
	integrationCatalog, err := serviceintegrations.Default()
	if cacheDir, cacheErr := Shared.CacheDir(); cacheErr == nil {
		if cached, loadErr := serviceintegrations.LoadCached(cacheDir); loadErr == nil {
			integrationCatalog = cached
		} else {
			log.Printf("integrations: using embedded fallback: %v", loadErr)
		}
	} else {
		log.Printf("integrations: cache unavailable, using embedded fallback: %v", cacheErr)
	}
	if err != nil {
		log.Printf("integrations: embedded fallback unavailable: %v", err)
	}
	integrations := &serviceintegrations.Service{Core: core, Catalog: integrationCatalog}
	mcp := &servicemcp.Service{Core: core, Catalog: integrationCatalog}
	mcpConnect := &servicemcpconnect.Service{Core: core, MCP: mcp, Catalog: integrationCatalog}
	artifacts := &serviceartifacts.Service{Core: core}
	uploads := &serviceuploads.Service{Core: core}
	browser := &servicebrowser.Service{}
	code := &servicecode.Service{Core: core}
	skillsCacheDir, err := Shared.CacheDir()
	if err != nil {
		log.Printf("skills: cache directory unavailable: %v", err)
	}
	skills, err := serviceskills.New(core, skillsCacheDir, skillsIndexURL(), serviceupdater.Version)
	if err != nil {
		log.Printf("skills: registry starting from embedded baseline: %v", err)
		skills = &serviceskills.Service{Core: core}
	}
	chat := &servicechat.Service{Core: core, Permissions: permissions, MCP: mcp, MCPConnect: mcpConnect, Skills: skills, Artifacts: artifacts, Browser: browser, Code: code}
	// When a sign-in settles, the connector hands the turn back to the agent
	// instead of waiting for the user to say "I connected". Chat is set here
	// rather than constructed inside the connector because Chat imports
	// MCPConnect — a field like this is the only direction that compiles.
	mcpConnect.OnSettled = func(agentID, text string) {
		res := chat.Steer(agentID, text)
		if res.Error != nil {
			log.Printf("mcpconnect: steering run for %s refused: %s", agentID, res.Error.Message)
		}
	}
	notifier := notifications.New()
	var window *application.WebviewWindow
	alerts := messagealerts.New(core, systemNotifier{service: notifier}, func() bool { return window != nil && window.IsVisible() && !window.IsMinimised() && window.IsFocused() })
	scheduler := &servicescheduler.Service{Core: core, Chat: chat}
	goals := Responsibility.New(core, chat)
	goals.SetComposioProvider(mcp.Composio)
	briefings := Briefing.New(core, chat, mcp)
	// Propose-first background behaviours. Every one of them queues a card for
	// the user; none acts on its own unless its explicit auto switch is on.
	proactive := serviceproactive.New(core, chat)
	organizer := serviceorganizer.New(core, proactive)
	routines := serviceroutines.New(core, proactive)
	routines.SetGoalCreator(func(ctx context.Context, agentID, title, goal string, criteria []string, schedule spec.Schedule) (string, error) {
		r, err := goals.CreateProposed(ctx, agentID, title, goal, criteria, schedule)
		if err != nil {
			return "", err
		}
		return r.ID, nil
	})
	inboxAgent := serviceinbox.New(core, proactive, mcp.Composio)
	account.BeforeTenantChange = func() func() {
		releaseBriefings := Briefing.FenceTenant(briefings)
		releaseGoals := Responsibility.FenceTenant(goals)
		releaseNotifications := messagealerts.FenceTenant(alerts)
		return func() { releaseNotifications(); releaseGoals(); releaseBriefings() }
	}
	models.BeforeAgentDelete = func(agent string) error { return Responsibility.RemoveAgent(goals, agent) }
	chat.GoalsEnabled = func() bool { return true }
	chat.GoalTool = func(ctx context.Context, agent, origin, text, name, args string) (string, error) {
		return Responsibility.InteractiveTool(goals, ctx, agent, origin, text, name, args)
	}
	// Updater is constructed before the application so it can be bound as a
	// service; its Updater field is app.Updater, assigned once the app exists.
	updates := &serviceupdater.Service{Core: core}
	// A silent update must never restart under a live turn or a handover.
	updates.Idle = func() bool { return !chat.AnyBusy() && !browser.TakenOver() }
	windowReady := make(chan struct{})
	returnToDesktop := func(raw string) {
		if raw == "argus://auth/complete" {
			<-windowReady
			window.Show().Focus()
			window.EmitEvent("account:auth-complete")
		}
	}

	app := application.New(application.Options{
		Name:        "Argus Agent",
		Description: "Your AI Pro Active Teammate",
		Icon:        appIcon,
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.anyscapelabs.argus",
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				for _, arg := range data.Args {
					returnToDesktop(arg)
				}
				if len(data.Args) <= 1 {
					<-windowReady
					window.Show().Focus()
				}
			},
		},
		Services: []application.Service{
			application.NewService(account),
			application.NewService(providers),
			application.NewService(models),
			application.NewService(catalog),
			application.NewService(&servicepreferences.Service{Core: core}),
			application.NewService(permissions),
			application.NewService(integrations),
			application.NewService(mcp),
			application.NewService(mcpConnect),
			application.NewService(artifacts),
			application.NewService(uploads),
			application.NewService(chat),
			application.NewService(notifier),
			application.NewService(alerts),
			application.NewService(scheduler),
			application.NewService(goals),
			application.NewService(briefings),
			application.NewService(proactive),
			application.NewService(organizer),
			application.NewService(routines),
			application.NewService(inboxAgent),
			application.NewService(updates),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		// Name the GTK application so Wayland/GNOME group the window and its
		// tray icon under Argus instead of the framework's default
		// "org.wails.argus" identity.
		Linux: application.LinuxOptions{
			ProgramName:                   "argus",
			ApplicationID:                 "com.anyscapelabs.argus",
			DisableQuitOnLastWindowClosed: true,
		},
	})
	core.PickerHook = models.Picker
	updates.Updater = app.Updater
	configureUpdater(app)
	// Argus lives in the system tray. Registering the login item on every start
	// keeps it pointing at this executable, so the app comes back by itself
	// after a sign-in (and after an update moved the binary).
	if err := servicestartup.Enable(app.Autostart); err != nil {
		log.Printf("startup: could not register launch at login: %v", err)
	}

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Argus",
		// Frameless drops the native title bar and window decorations on every
		// platform. On Linux this is `gtk_window_set_decorated(FALSE)`; the
		// runtime then takes over edge resizing itself (a 5px band at each edge,
		// active only while the `frameless` flag is set), so resize survives the
		// removal of the WM-drawn frame. Dragging the window uses the
		// `--wails-draggable: drag` property already set on <body>.
		Frameless:  true,
		Width:      1000,
		Height:     618,
		StartState: application.WindowStateMaximised,
		// A login launch (the autostart item passes --background) starts in
		// the system tray instead of dropping a window on the desktop.
		Hidden: launchedInBackground(),
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		// Matches the frontend's black canvas (#000000) so the native window
		// underlay and the webview are the same colour during load and resize.
		BackgroundColour: application.NewRGB(0, 0, 0),
		URL:              "/",
	})
	lifecycle := newBackgroundLifecycle(app, window, appIcon)
	close(windowReady)
	app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(event *application.ApplicationEvent) {
		returnToDesktop(event.Context().URL())
	})
	notifier.OnNotificationResponse(func(result notifications.NotificationResult) {
		if result.Error == nil && result.Response.ID != "" && result.Response.ActionIdentifier == notifications.DefaultActionIdentifier {
			lifecycle.show()
			messagealerts.Open(alerts, result.Response.ID)
		}
	})
	core.Notifier(func(name string, data any) {
		application.Get().Event.Emit(name, data)
		lifecycle.handleEvent(name)
	})

	learningCtx, learningCancel := context.WithCancel(context.Background())
	Learning.Start(learningCtx, core.DB)
	defer learningCancel()

	skillsCtx, skillsCancel := context.WithCancel(context.Background())
	skills.Start(skillsCtx)
	defer skillsCancel()

	err = app.Run()

	if err != nil {
		log.Fatal(err)
	}
}

// skillsIndexURL is the signed registry manifest; the env override is for
// staging against a different bucket without rebuilding the app.
func skillsIndexURL() string {
	if url := strings.TrimSpace(os.Getenv("ARGUS_SKILLS_INDEX_URL")); url != "" {
		return url
	}
	return serviceskills.DefaultIndexURL
}

// launchedInBackground reports whether this process was started by the login
// item, which opens the window hidden so the app waits in the system tray.
func launchedInBackground() bool {
	for _, arg := range os.Args[1:] {
		if arg == servicestartup.LaunchAtLoginFlag {
			return true
		}
	}
	return false
}

// updateRepo is the GitHub repository the release workflow publishes to.
// ARGUS_UPDATE_REPO overrides it for staging or for testing against a fork.
func updateRepo() string {
	if repo := strings.TrimSpace(os.Getenv("ARGUS_UPDATE_REPO")); repo != "" {
		return repo
	}
	return "anyscapelabs/argus"
}

// configureUpdater points the framework's self-updater at the app's GitHub
// releases. WindowNone keeps its own update window closed: the "This App"
// settings page is the UI, and Services/Updater drives the flow through
// app.Updater.
func configureUpdater(app *application.App) {
	provider, err := github.New(github.Config{
		Repository:    updateRepo(),
		AssetMatcher:  serviceupdater.AssetMatcher,
		ChecksumAsset: "SHA256SUMS",
	})
	if err != nil {
		log.Printf("updater: provider unavailable: %v", err)
		return
	}
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: serviceupdater.Version,
		Providers:      []updater.Provider{provider},
		Window:         updater.WindowNone,
	}); err != nil {
		log.Printf("updater: init failed: %v", err)
	}
}
