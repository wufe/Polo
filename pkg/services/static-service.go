package services

import (
	"embed"
	"io"
	"io/fs"
	"net/http"
	"time"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

//go:embed static/*
var static embed.FS

type StaticService struct {
	utils.RWLocker
	isDev                bool
	devServer            *DevServer
	FileSystem           fs.FS
	sessionHelperContent string
	log                  logging.Logger
	configuration        *models.RootConfiguration
}

func NewStaticService(
	environment utils.Environment,
	logger logging.Logger,
	configuration *models.RootConfiguration,
	devServer *DevServer,
) *StaticService {
	service := &StaticService{
		RWLocker:      utils.GetMutex(environment),
		isDev:         environment.IsDev(),
		devServer:     devServer,
		log:           logger,
		configuration: configuration,
	}
	service.initStaticFileSystem()
	return service
}

func (s *StaticService) SetSessionHelperContent(helper string) {
	s.Lock()
	defer s.Unlock()
	s.sessionHelperContent = helper
}

func (s *StaticService) GetSessionHelperContent() string {
	s.RLock()
	defer s.RUnlock()
	return s.sessionHelperContent
}

// devSessionHelperRefresh is how often the session helper is read again from the dev server
const devSessionHelperRefresh = 10 * time.Second

func (s *StaticService) LoadSessionHelper() {
	if s.isDev {
		// In development the helper comes from the Vite dev server, which keeps rebuilding it
		go func() {
			client := &http.Client{Timeout: 10 * time.Second}
			for {
				if base := s.devServer.URL(); base != "" {
					s.fetchDevSessionHelper(client, base+"/_polo_/public/session-helper.html")
				}
				time.Sleep(devSessionHelperRefresh)
			}
		}()
		return
	}
	file, err := s.FileSystem.Open("session-helper.html")
	if err != nil {
		s.log.Errorf("Error while getting session helper: %s", err.Error())
		return
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		s.log.Errorf("Error while reading session helper content: %s", err.Error())
		return
	}
	s.SetSessionHelperContent(string(content))
}

func (s *StaticService) fetchDevSessionHelper(client *http.Client, url string) {
	resp, err := client.Get(url)
	if err != nil {
		s.log.Errorf("Error while getting session helper: %s", err.Error())
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		s.log.Errorf("Error while reading session helper response: %s", err.Error())
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.log.Errorf("Error while getting session helper: %s", resp.Status)
		return
	}
	s.SetSessionHelperContent(string(body))
}

func (s *StaticService) GetManager() []byte {
	file, err := s.FileSystem.Open("manager.html")
	if err != nil {
		s.log.Errorf("error opening file: %s", err)
		return nil
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		s.log.Errorf("Could not read manager.html")
		return nil
	}
	content, err = s.configuration.InjectManagerConfiguration(content)
	if err != nil {
		s.log.Errorf("error serializing configuration: %s", err)
		return nil
	}
	return content
}

func (s *StaticService) initStaticFileSystem() {
	if !s.isDev {
		var err error
		s.FileSystem, err = fs.Sub(static, "static")
		if err != nil {
			panic(err)
		}
	}
}
