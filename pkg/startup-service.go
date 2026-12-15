package pkg

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/background"
	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/events"
	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/http/rest"
	"github.com/wufe/polo/pkg/integrations"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"

	_ "net/http/pprof"
)

type Startup struct {
	configuration       *models.RootConfiguration
	applications        []*models.Application
	handler             *rest.Handler
	integrationsHandler *integrations.Handler
	static              *services.StaticService
	devServer           *services.DevServer
	health              *services.Health
	runtimes            *runtime.Registry
	appStorage          *storage.Application
	sesStorage          *storage.Session
	mediator            *background.Mediator
	applicationBuilder  *models.ApplicationBuilder
	sessionBuilder      *models.SessionBuilder
	database            storage.Database
	commandRunner       execution.CommandRunner
	events              *events.Hub
	notes               *services.NotesService
	backgroundExits     *storage.BackgroundExits
	auth                *auth.Authenticator
	// folder is Polo's (POLO_CWD, else the executable's): where the setup code is written
	folder string
	// sessionsLimit is global.max_concurrent_sessions as the build worker applies it
	sessionsLimit *models.SessionsLimit
	// subApplications makes the applications of the templates (nil: none)
	subApplications *services.SubApplications
	log             logging.Logger
	// stop ends the background loops (the expiry of the notes, the tidying of the output of the
	// background processes)
	stop chan struct{}

	stopOnce     sync.Once
	serversMutex sync.Mutex
	servers      []*http.Server

	sessionBuildWorker       *background.SessionBuildWorker
	sessionStartWorker       *background.SessionStartWorker
	sessionCleanWorker       *background.SessionCleanWorker
	sessionFilesystemWorker  *background.SessionFilesystemWorker
	sessionDestroyWorker     *background.SessionDestroyWorker
	sessionHealthcheckWorker *background.SessionHealthcheckWorker
	applicationInitWorker    *background.ApplicationInitWorker
	applicationFetchWorker   *background.ApplicationFetchWorker
}

type StartupParams struct {
	Configuration *models.RootConfiguration
	// Applications is initially loaded from DI's AddConfiguration method
	Applications        []*models.Application
	Handler             *rest.Handler
	IntegrationsHandler *integrations.Handler
	Static              *services.StaticService
	DevServer           *services.DevServer
	Health              *services.Health
	Runtimes            *runtime.Registry
	AppStorage          *storage.Application
	SesStorage          *storage.Session
	Mediator            *background.Mediator
	ApplicationBuilder  *models.ApplicationBuilder
	SessionBuilder      *models.SessionBuilder
	Database            storage.Database
	CommandRunner       execution.CommandRunner
	Events              *events.Hub
	Notes               *services.NotesService
	BackgroundExits     *storage.BackgroundExits
	Auth                *auth.Authenticator
	Folder              string
	SessionsLimit       *models.SessionsLimit
	SubApplications     *services.SubApplications
	Logger              logging.Logger

	SessionBuildWorker       *background.SessionBuildWorker
	SessionStartWorker       *background.SessionStartWorker
	SessionCleanWorker       *background.SessionCleanWorker
	SessionFilesystemWorker  *background.SessionFilesystemWorker
	SessionDestroyWorker     *background.SessionDestroyWorker
	SessionHealthcheckWorker *background.SessionHealthcheckWorker
	ApplicationInitWorker    *background.ApplicationInitWorker
	ApplicationFetchWorker   *background.ApplicationFetchWorker
}

type StartupOptions struct {
	WatchApplications bool
	LoadSessionHelper bool
	StartServer       bool
	// StartDevServer starts Vite in development (GO_ENV=development)
	StartDevServer bool
	// WatchAtStart starts the watched branches as soon as their application is ready (after
	// the sessions of the last run are back), not one fetch.interval later
	WatchAtStart bool
}

func NewStartup(params StartupParams) *Startup {
	return &Startup{
		configuration:       params.Configuration,
		applications:        params.Applications,
		handler:             params.Handler,
		integrationsHandler: params.IntegrationsHandler,
		static:              params.Static,
		devServer:           params.DevServer,
		health:              params.Health,
		runtimes:            params.Runtimes,
		appStorage:          params.AppStorage,
		sesStorage:          params.SesStorage,
		mediator:            params.Mediator,
		applicationBuilder:  params.ApplicationBuilder,
		sessionBuilder:      params.SessionBuilder,
		database:            params.Database,
		commandRunner:       params.CommandRunner,
		events:              params.Events,
		notes:               params.Notes,
		backgroundExits:     params.BackgroundExits,
		auth:                params.Auth,
		folder:              params.Folder,
		sessionsLimit:       params.SessionsLimit,
		subApplications:     params.SubApplications,
		log:                 params.Logger,
		stop:                make(chan struct{}),

		sessionBuildWorker:       params.SessionBuildWorker,
		sessionStartWorker:       params.SessionStartWorker,
		sessionCleanWorker:       params.SessionCleanWorker,
		sessionFilesystemWorker:  params.SessionFilesystemWorker,
		sessionDestroyWorker:     params.SessionDestroyWorker,
		sessionHealthcheckWorker: params.SessionHealthcheckWorker,
		applicationInitWorker:    params.ApplicationInitWorker,
		applicationFetchWorker:   params.ApplicationFetchWorker,
	}
}

func (s *Startup) Start(options *StartupOptions) {
	if options == nil {
		options = &StartupOptions{
			WatchApplications: true,
			LoadSessionHelper: true,
			StartServer:       true,
			StartDevServer:    true,
			WatchAtStart:      true,
		}
	}
	if options.WatchAtStart {
		s.applicationInitWorker.WatchAtStart()
	}

	s.sessionBuildWorker.Start()
	s.sessionStartWorker.Start()
	s.sessionCleanWorker.Start()
	s.sessionFilesystemWorker.Start()
	s.sessionDestroyWorker.Start()
	s.sessionHealthcheckWorker.Start()
	s.applicationInitWorker.Start()
	s.applicationFetchWorker.Start()

	s.loadApplications()
	s.storeApplications()
	if options.WatchApplications {
		s.watchConfiguration(context.Background())
	}
	s.loadSessions()
	s.startSessions()
	s.applicationInitWorker.SessionsLoaded()
	if s.notes != nil {
		go s.notes.ExpireNotes(s.stop)
	}
	go s.tidyBackgroundOutputs()
	if options.StartDevServer && s.devServer != nil {
		if err := s.devServer.Start(); err != nil {
			s.log.Errorf("The Vite dev server did not start: %s", err)
		}
	}
	if options.LoadSessionHelper {
		s.static.LoadSessionHelper()
	}

	if s.configuration.Global.Debug {
		s.startDebugServer()
	}

	if s.configuration.Global.Integrations.Enabled {
		s.startIntegrationServer()
	}

	// Applications and sessions are loaded: probes may route traffic here
	if s.health != nil {
		s.health.SetReady()
	}

	if options.StartServer {
		// While Polo has no admin, the code that creates one
		if s.auth != nil {
			s.auth.OfferSetup(s.folder, s.configuration.Global.PublicURL)
		}
		s.startServer()
	}
}

func (s *Startup) loadApplications() {
	for _, application := range s.applications {
		go func(a *models.Application) {
			err := s.mediator.ApplicationInit.Enqueue(a)
			if err != nil {
				s.log.Errorf("Error while loading application: %s", err.Error())
			}
		}(application)
	}
}

func (s *Startup) storeApplications() {
	for _, application := range s.applications {
		s.appStorage.Add(application)
	}
}

// watchConfiguration reads the configuration files again every 2 seconds: an application whose
// configuration changed takes it (an edit that makes it invalid leaves it as it was), a new one
// is loaded; one gone from its file stays until Polo restarts. Of global, max_concurrent_sessions
// applies at once; the rest waits for a restart
func (s *Startup) watchConfiguration(ctx context.Context) {
	files := s.configuration.Files
	for _, file := range files {
		s.log.Infof("Watching file %s", file)
	}
	watch := &configurationWatch{logged: map[string]string{}, globals: map[string]models.GlobalConfiguration{}}
	// The problems of each file are logged once (the loader did, at start)
	s.reloadConfigurations(files, watch, true)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			s.reloadConfigurations(files, watch, false)
		}
	}()
}

// configurationWatch is what the reading of the files keeps from one pass to the next
type configurationWatch struct {
	// logged are the problems of each file, as last logged
	logged map[string]string
	// globals are the global sections of the files, as last read (the files that fail to parse
	// keep theirs)
	globals map[string]models.GlobalConfiguration
	// overLimit is the warning about the applications' limits, as last logged
	overLimit string
}

// reloadConfigurations reads the files again: their applications, then global's
// max_concurrent_sessions, and what the applications' own limits add up to
func (s *Startup) reloadConfigurations(files []string, watch *configurationWatch, quiet bool) {
	for _, file := range files {
		if global, ok := s.reloadConfiguration(file, watch.logged, quiet); ok {
			watch.globals[file] = global
		}
	}
	s.applySessionsLimit(files, watch)
}

// applySessionsLimit takes global.max_concurrent_sessions as the files say it now (the last file
// with a global section, as at start), and warns once when the applications' own limits add up to
// more
func (s *Startup) applySessionsLimit(files []string, watch *configurationWatch) {
	if s.sessionsLimit == nil {
		return
	}
	global := models.GlobalConfiguration{}
	for _, file := range files {
		if read, ok := watch.globals[file]; ok && !reflect.DeepEqual(read, models.GlobalConfiguration{}) {
			global = read
		}
	}
	limit := global.MaxConcurrentSessions
	if limit == 0 {
		limit = storage.DefaultMaxConcurrentSessions
	}
	if before := s.sessionsLimit.Set(limit); before != limit {
		s.log.Infof("global.max_concurrent_sessions is %d (it was %d): taken at once", limit, before)
	}
	configurations := []models.ApplicationConfiguration{}
	for _, application := range s.appStorage.GetAll() {
		configurations = append(configurations, application.GetConfiguration())
	}
	if warning := models.SessionsOverLimit(limit, configurations); warning != watch.overLimit {
		if warning != "" {
			s.log.Warnf("Configuration: %s", warning)
		}
		watch.overLimit = warning
	}
}

// reloadConfiguration applies what a configuration file says now to its applications, and returns
// its global section (false: the file could not be read); quiet takes its problems as logged already
func (s *Startup) reloadConfiguration(file string, logged map[string]string, quiet bool) (models.GlobalConfiguration, bool) {
	// Read quietly: problems get logged once, when they change
	rootConfig, warnings, invalid, err := storage.ReadConfiguration(file, s.applicationBuilder)
	if err != nil {
		return models.GlobalConfiguration{}, false
	}
	loaded := map[string]*models.Application{}
	for _, application := range s.appStorage.GetAll() {
		loaded[application.GetConfiguration().Name] = application
	}
	inFile := func(application *models.Application) bool {
		var filename string
		application.WithRLock(func(a *models.Application) { filename = a.Filename })
		return filename == file
	}
	problems := []string{}
	named := map[string]bool{}
	// invalidNow are the applications (and templates) an edit made invalid: they stay as they were
	invalidNow := map[string]bool{}
	for _, problem := range invalid {
		var invalidApplication *storage.InvalidApplicationError
		if errors.As(problem, &invalidApplication) {
			named[invalidApplication.Name] = true
			invalidNow[invalidApplication.Name] = true
			if application, ok := loaded[invalidApplication.Name]; ok && inFile(application) {
				problems = append(problems, problem.Error()+" (its configuration stays as it was)")
				continue
			}
		}
		problems = append(problems, problem.Error())
	}
	changed := false
	for _, c := range rootConfig.ApplicationConfigurations {
		named[c.Name] = true
		application, ok := loaded[c.Name]
		// The file writes a sub-application of that name itself: it takes it over, sessions and all
		if ok && application.GetConfiguration().Template != "" {
			application.WithLock(func(a *models.Application) { a.Filename = file })
			s.log.Infof("[APP:%s] Written in %s: no longer a sub-application of %s", c.Name, filepath.Base(file), application.GetConfiguration().Template)
		}
		if !ok {
			if other := s.loadedAs(c.Name); other != "" {
				problems = append(problems, fmt.Sprintf("application %s left out: %s is loaded already (names are compared without case)", c.Name, other))
				continue
			}
			s.addApplication(c, file)
			changed = true
			continue
		}
		if !inFile(application) {
			problems = append(problems, fmt.Sprintf("application %s left out: another file has it already", c.Name))
			continue
		}
		conf := application.GetConfiguration()
		if models.ConfigurationAreEqual(conf, *c) {
			continue
		}
		s.log.Infof("[APP:%s] Configuration changed", c.Name)
		application.SetConfiguration(*c)
		for _, session := range s.sesStorage.GetByApplicationName(c.Name) {
			session.InitializeConfiguration()
		}
		changed = true
	}
	if s.subApplications != nil {
		changed = s.reloadSubApplications(file, rootConfig.Templates, invalidNow, named, inFile, &problems) || changed
	}
	// Removed (or renamed): it runs until Polo restarts, see TD-010; a sub-application goes
	for name, application := range loaded {
		if named[name] || !inFile(application) {
			continue
		}
		if conf := application.GetConfiguration(); conf.Template != "" {
			s.removeApplication(application, fmt.Sprintf("%s no longer makes it (its folder %s is gone from the branch, or the template changed)", conf.Template, conf.Folder))
			changed = true
			continue
		}
		if s.subApplications != nil && s.subApplications.Template(name) != nil {
			problems = append(problems, fmt.Sprintf("application %s is a template now: Polo keeps running it until it restarts", name))
			continue
		}
		problems = append(problems, fmt.Sprintf("application %s is no longer in the file: Polo keeps it until it restarts", name))
	}
	if changed {
		for _, warning := range warnings {
			s.log.Warnf("Configuration file %s: %s", file, warning)
		}
	}
	if report := strings.Join(problems, "\n"); report != logged[file] {
		for _, problem := range problems {
			if quiet {
				break
			}
			s.log.Errorf("Configuration file %s: %s", file, problem)
		}
		logged[file] = report
	}
	return rootConfig.Global, true
}

// reloadSubApplications gives the templates of a file to the sub-applications (those an edit made
// invalid keep what they were), and loads, changes or leaves out what they make: a name another
// application has is left out, and said; named gets the names it loads
func (s *Startup) reloadSubApplications(file string, templates []*models.ApplicationTemplate, invalidNow map[string]bool, named map[string]bool, inFile func(*models.Application) bool, problems *[]string) bool {
	*problems = append(*problems, s.subApplications.SetTemplates(file, templates, invalidNow)...)
	generated, generationProblems := s.subApplications.Generated(file)
	*problems = append(*problems, generationProblems...)
	changed := false
	taken := map[string]string{}
	for _, g := range generated {
		c := g.Configuration
		where := fmt.Sprintf("sub-application %s (folder %s of %s)", c.Name, c.Folder, c.Template)
		if folder, ok := taken[strings.ToLower(c.Name)]; ok {
			*problems = append(*problems, fmt.Sprintf("%s left out: the folder %s makes an application of that name already", where, folder))
			continue
		}
		if named[c.Name] {
			*problems = append(*problems, fmt.Sprintf("%s left out: %s has an application of that name", where, filepath.Base(file)))
			continue
		}
		application := s.appStorage.Get(c.Name)
		if application == nil {
			taken[strings.ToLower(c.Name)] = c.Folder
			named[c.Name] = true
			s.addApplication(c, file)
			changed = true
			continue
		}
		conf := application.GetConfiguration()
		if conf.Template == "" || conf.Name != c.Name || !inFile(application) || (conf.Template != c.Template) {
			*problems = append(*problems, fmt.Sprintf("%s left out: the application %s has that name already (names are compared without case)", where, conf.Name))
			continue
		}
		taken[strings.ToLower(c.Name)] = c.Folder
		named[c.Name] = true
		if models.ConfigurationAreEqual(conf, *c) {
			continue
		}
		s.log.Infof("[APP:%s] Configuration changed", c.Name)
		application.SetConfiguration(*c)
		for _, session := range s.sesStorage.GetByApplicationName(c.Name) {
			session.InitializeConfiguration()
		}
		changed = true
	}
	return changed
}

// removeApplication takes an application out of Polo (a sub-application whose folder is gone):
// its sessions stop, its fetches end; its review notes stay, for when it comes back. Its clone
// stays in the sessions folder, see TD-012
func (s *Startup) removeApplication(application *models.Application, reason string) {
	conf := application.GetConfiguration()
	s.log.Infof("[APP:%s] Removed: %s", conf.Name, reason)
	application.Remove()
	for _, session := range s.sesStorage.GetByApplicationName(conf.Name) {
		if !session.IsAlive() {
			continue
		}
		session.LogInfo([]byte("Stopping: the application is removed, " + reason))
		session.SetKillReason(models.KillReasonStopped)
		go s.mediator.DestroySession.Enqueue(session, nil)
	}
	s.appStorage.Remove(application)
}

// loadedAs is the name of the application loaded with that name, in another case ("" for none)
func (s *Startup) loadedAs(name string) string {
	for _, application := range s.appStorage.GetAll() {
		if loaded := application.GetConfiguration().Name; strings.EqualFold(loaded, name) {
			return loaded
		}
	}
	return ""
}

// addApplication loads an application added to a configuration file
func (s *Startup) addApplication(conf *models.ApplicationConfiguration, file string) {
	application, err := s.applicationBuilder.Build(conf, file)
	if err != nil {
		s.log.Errorf("Configuration file %s: application %s left out: %s", file, conf.Name, err.Error())
		return
	}
	s.log.Infof("[APP:%s] Added from %s", conf.Name, file)
	s.appStorage.Add(application)
	go func() {
		if err := s.mediator.ApplicationInit.Enqueue(application); err != nil {
			s.log.Errorf("Error while loading application: %s", err.Error())
		}
	}()
}

func (s *Startup) loadSessions() {
	s.sesStorage.LoadSessions(s.appStorage, s.sessionBuilder)
}

func (s *Startup) startSessions() {
	for _, session := range s.sesStorage.GetAllAliveSessions() {
		// A held session runs nothing yet: it waits for a confirmation (recycle.replace: confirm)
		if session.IsHeld() {
			continue
		}
		if s.runtimes != nil {
			if sessionRuntime, err := s.runtimes.For(session); err == nil {
				sessionRuntime.Resume(session)
			}
		}
		s.mediator.HealthcheckSession.Enqueue(queues.SessionHealthcheckInput{
			Session: session,
		})
	}
}

// newServer builds an HTTP server with timeouts that protect it from clients
// sending their headers slowly. There is no write timeout: build logs and
// proxied responses may legitimately stream for a long time.
func (s *Startup) newServer(address string, handler http.Handler) *http.Server {
	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	s.serversMutex.Lock()
	s.servers = append(s.servers, server)
	s.serversMutex.Unlock()
	return server
}

// startServer serves the main server; it returns once Shutdown stops it
func (s *Startup) startServer() {
	address := fmt.Sprintf("%s:%d", s.configuration.Global.Host, s.configuration.Global.Port)

	server := s.newServer(address, s.handler.Handler)

	s.log.Infof("Server started on address %s", address)
	var err error
	if s.configuration.Global.Port == 443 {
		err = server.ListenAndServeTLS(s.configuration.Global.TLSCertFile, s.configuration.Global.TLSKeyFile)
	} else {
		err = server.ListenAndServe()
	}
	if !errors.Is(err, http.ErrServerClosed) {
		panic(err)
	}
}

// startDebugServer serves pprof, on the loopback interface only:
// it exposes memory contents and must never be reachable from the network
func (s *Startup) startDebugServer() {
	address := "127.0.0.1:7779"
	s.log.Infof("Starting debug server on address %s", address)

	server := s.newServer(address, http.DefaultServeMux)
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			s.log.Errorf("Debug server stopped: %s", err)
		}
	}()
}

func (s *Startup) startIntegrationServer() {
	address := fmt.Sprintf("%s:%d", s.configuration.Global.Integrations.Server.Host, s.configuration.Global.Integrations.Server.Port)

	server := s.newServer(address, s.integrationsHandler.Router)

	s.log.Infof("Starting integrations server on address %s", address)
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			panic(err)
		}
	}()
}

// Shutdown stops the servers (waiting for the requests in progress until ctx ends),
// kills the commands still running and closes the database.
// Sessions stay as they are: the next start resumes the alive ones.
func (s *Startup) Shutdown(ctx context.Context) {
	s.log.Infof("Shutting down")
	if s.health != nil {
		s.health.SetNotReady("shutting down")
	}

	// Event streams never end on their own: end them first, or the servers wait for them
	if s.events != nil {
		s.events.Close()
	}

	s.serversMutex.Lock()
	servers := s.servers
	s.serversMutex.Unlock()
	for _, server := range servers {
		if err := server.Shutdown(ctx); err != nil {
			s.log.Warnf("Server %s did not stop cleanly: %s", server.Addr, err)
		}
	}

	// Commands run in process groups of their own: the signal that stops Polo
	// does not reach them
	if s.commandRunner != nil {
		if killed := s.commandRunner.KillAll(); killed > 0 {
			s.log.Infof("Killed %d running commands", killed)
		}
	}

	if s.devServer != nil {
		s.devServer.Stop()
	}

	s.stopOnce.Do(func() { close(s.stop) })
	if s.database != nil {
		if err := s.database.Close(); err != nil {
			s.log.Warnf("Error while closing the database: %s", err)
		}
	}
}

// backgroundTidyInterval is how often the kept ends of the background processes expire, and the
// files of their output no session follows any more go
const backgroundTidyInterval = time.Hour

// tidyBackgroundOutputs removes the kept ends of the background processes past their retention
// (logs.exit_retention), and the output files of processes no alive session has (see
// background.SweepBackgroundOutputs): now, then every backgroundTidyInterval until stop is closed
func (s *Startup) tidyBackgroundOutputs() {
	for {
		now := time.Now()
		if s.backgroundExits != nil {
			if removed, err := s.backgroundExits.Expire(now); err != nil {
				s.log.Errorf("Could not expire the kept ends of the background commands: %s", err)
			} else if removed > 0 {
				s.log.Debugf("%d kept ends of background commands expired", removed)
			}
		}
		alive := map[string]bool{}
		for _, session := range s.sesStorage.GetAllAliveSessions() {
			alive[session.UUID] = true
		}
		if removed := background.SweepBackgroundOutputs(s.configuration.Global.SessionsFolder, alive, now); removed > 0 {
			s.log.Debugf("%d output files of background commands no session has removed", removed)
		}
		select {
		case <-s.stop:
			return
		case <-time.After(backgroundTidyInterval):
		}
	}
}
