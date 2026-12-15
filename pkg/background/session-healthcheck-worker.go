package background

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
	"github.com/wufe/polo/pkg/utils"
)

type SessionHealthcheckWorker struct {
	sessions *utils.ThreadSafeSlice
	mediator *Mediator
	runtimes *runtime.Registry
	log      logging.Logger
}

func NewSessionHealthcheckWorker(
	mediator *Mediator,
	runtimes *runtime.Registry,
	logger logging.Logger,
) *SessionHealthcheckWorker {
	worker := &SessionHealthcheckWorker{
		sessions: &utils.ThreadSafeSlice{
			Elements: []interface{}{},
		},
		mediator: mediator,
		runtimes: runtimes,
		log:      logger,
	}
	return worker
}

func (w *SessionHealthcheckWorker) Start() {
	w.startAcceptingSessionHealthcheckingRequests()
}

func (w *SessionHealthcheckWorker) startAcceptingSessionHealthcheckingRequests() {
	go func() {
		for {
			request := <-w.mediator.HealthcheckSession.RequestChan
			foundSession := w.sessions.Find(request.Session)
			if foundSession == nil {
				w.startHealthchecking(request.Session)
			} else {
				w.log.Errorln("ALREADY THERE")
			}
			w.mediator.HealthcheckSession.ResponseChan <- struct{}{}
		}
	}()
}

func (w *SessionHealthcheckWorker) startHealthchecking(session *models.Session) {
	session.GetEventBus().PublishEvent(models.SessionEventTypeHealthcheckStarted, session)
	w.sessions.Push(session)
	go func() {

		conf := session.GetConfiguration()
		maxRetries := conf.Healthcheck.MaxRetries
		healthcheck := conf.Healthcheck
		interval := intervalFromSeconds(healthcheck.RetryInterval)

		retryCount := 0
		// why the last probe failed, at the end of the lines that say it did
		failure := ""

		time.Sleep(interval)

		for {
			// Failed or destroyed
			if !session.GetStatus().IsAlive() {
				w.sessions.Remove(session)
				return
			}

			target, err := url.Parse(session.GetTarget())
			if err != nil {
				session.LogError([]byte(fmt.Sprintf("Could not parse target URL: %s", err.Error())))
				w.log.Errorln("Could not parse target URL", err)
				w.mediator.DestroySession.Enqueue(session, nil)
				w.sessions.Remove(session)
				return
			}
			healthy, err := false, error(nil)
			if sessionRuntime, runtimeErr := w.runtimes.For(session); runtimeErr != nil {
				err = runtimeErr
			} else {
				healthy, err = sessionRuntime.Probe(context.Background(), session, target)
			}
			failure = ""
			if err != nil {
				w.log.Debugf("Healthcheck of session %s: %s", session.UUID, err.Error())
				failure = ": " + err.Error()
			}
			if !healthy {
				retryCount++

				// Its server is gone (it crashed, or did not survive a restart of the machine):
				// no attempt left can pass, waiting for all of them only delays the restart
				if pid, gone := serverGone(session); gone {
					session.LogError([]byte(fmt.Sprintf("The server of the session (pid %d) is not running: not waiting for the healthcheck", pid)))
					retryCount = maxRetries
				}

				if session.GetStatus() == models.SessionStatusStarted {
					session.LogWarn([]byte("Session health degraded"))
					session.SetStatus(models.SessionStatusDegraded)
				}
				if retryCount >= maxRetries {

					// A session that ran, then stopped answering, failed as well: startup.retries
					// starts it again (it used to stay stopped until a new commit)
					if status := session.GetStatus(); status == models.SessionStatusStarting || status == models.SessionStatusDegraded {
						session.SetKillReason(models.KillReasonHealthcheckFailed)
					}

					session.LogError([]byte("Session healthcheck failed. Destroying session" + failure))
					w.mediator.DestroySession.Enqueue(session, nil)
					w.sessions.Remove(session)
					session.GetEventBus().PublishEvent(models.SessionEventTypeHealthcheckFailed, session)
					session.GetEventBus().Close()
					return
				}

				session.LogError([]byte(fmt.Sprintf("[%d/%d] Session healthcheck failed. Retrying in %.2f seconds%s", retryCount, maxRetries, healthcheck.RetryInterval, failure)))
			} else {
				status := session.GetStatus()
				if status == models.SessionStatusStarting {
					session.LogInfo([]byte("Session available"))
					session.GetEventBus().PublishEvent(models.SessionEventTypeHealthcheckSucceded, session)
					session.GetEventBus().PublishEvent(models.SessionEventTypeSessionAvailable, session)
				}
				if status != models.SessionStatusStarted {
					w.mediator.StartSession.Enqueue(queues.SessionStartInput{
						Session: session,
					})
				}
				retryCount = 0
			}

			time.Sleep(interval)

		}
	}()
}

// serverGone tells whether the session runs background processes (fire_and_forget: its server)
// and none of them is alive any more; pid is one of them
func serverGone(session *models.Session) (pid int, gone bool) {
	processes := session.GetBackgroundProcesses()
	if len(processes) == 0 {
		return 0, false
	}
	for _, process := range processes {
		if execution.ProcessTreeAlive(process.PID) {
			return 0, false
		}
	}
	return processes[0].PID, true
}

// minProbeInterval keeps a misconfigured (zero or tiny) interval from
// turning the healthcheck into a busy loop against the session
const minProbeInterval = 100 * time.Millisecond

// intervalFromSeconds converts a configured number of seconds, possibly fractional
// (retry_interval: 0.5), into a duration. Converting the float to a Duration first
// truncated it: 1.5 became 1s and 0.5 became 0.
func intervalFromSeconds(seconds float32) time.Duration {
	interval := time.Duration(float64(seconds) * float64(time.Second))
	if interval < minProbeInterval {
		return minProbeInterval
	}
	return interval
}

// probeClient is shared by every healthcheck and warmup request, so connections get reused.
// Timeouts come from each request's context.
var probeClient = &http.Client{
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	},
}

// probe sends one request described by conf to url,
// and tells whether it answered with the expected status code
func probe(conf models.RequestConfiguration, url string, headers models.Headers, host string) (bool, error) {
	timeout := time.Duration(conf.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, conf.Method, url, nil)
	if err != nil {
		return false, fmt.Errorf("could not build the request: %w", err)
	}
	// A malformed header is skipped (and reported when the configuration is loaded)
	headers.ApplyTo(req)
	if host != "" {
		req.Header.Add("Host", host)
		req.Host = host
	}
	response, err := probeClient.Do(req)
	if err != nil {
		return false, err
	}
	// Drain (up to a limit) and close the body, or the connection leaks
	io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	response.Body.Close()
	if response.StatusCode != conf.Status {
		return false, fmt.Errorf("received status code %d, wanted %d", response.StatusCode, conf.Status)
	}
	return true, nil
}
