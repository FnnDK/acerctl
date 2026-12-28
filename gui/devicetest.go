package main

import (
	"context"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"acerctl/daemon/client"
	"acerctl/daemon/client/devicetest"
)

// eventDeviceTest carries the DeviceTestState after every change.
const eventDeviceTest = "devicetest"

// putBackLimit is how long closing the app waits for the settings to go back.
const putBackLimit = 15 * time.Second

// DeviceTestState is what the test dialog draws.
type DeviceTestState struct {
	Checks    []devicetest.Check   `json:"checks"`
	Question  *devicetest.Question `json:"question"` // waiting for the owner; nil otherwise
	IsRunning bool                 `json:"isRunning"`
	Error     string               `json:"error"`  // why it ended before the checks
	Result    *devicetest.Result   `json:"result"` // once every check was made; nil when stopped
}

// deviceTest is the run behind the test dialog. It has a connection of its
// own: it outlives a page change and still puts the settings back when the
// app closes.
type deviceTest struct {
	emit func(DeviceTestState)

	mu      sync.Mutex
	state   DeviceTestState
	stop    context.CancelFunc
	done    chan struct{}
	answers chan devicetest.Answer
}

// change edits the state and sends it to the frontend.
func (dt *deviceTest) change(edit func(state *DeviceTestState)) {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	edit(&dt.state)
	state := dt.state
	state.Checks = append([]devicetest.Check{}, state.Checks...)
	dt.emit(state)
}

func (dt *deviceTest) Update(index int, check devicetest.Check) {
	dt.change(func(state *DeviceTestState) { state.Checks[index] = check })
}

func (dt *deviceTest) Ask(ctx context.Context, question devicetest.Question) devicetest.Answer {
	select { // an answer clicked twice belongs to the question before
	case <-dt.answers:
	default:
	}
	dt.change(func(state *DeviceTestState) { state.Question = &question })
	defer dt.change(func(state *DeviceTestState) { state.Question = nil })
	select {
	case <-ctx.Done():
		return devicetest.NoAnswer
	case answer := <-dt.answers:
		return answer
	}
}

func (dt *deviceTest) start(isSession bool) error {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.state.IsRunning { // the page was reloaded meanwhile: show it again
		dt.emit(dt.state)
		return nil
	}
	daemonClient, err := client.Connect(isSession)
	if err != nil {
		return err
	}
	test, err := devicetest.New(daemonClient, nil)
	if err != nil {
		daemonClient.Close()
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	dt.stop, dt.done, dt.answers = stop, make(chan struct{}), make(chan devicetest.Answer, 1)
	dt.state = DeviceTestState{Checks: test.Checks(), IsRunning: true}
	go func() {
		defer close(dt.done)
		defer stop()
		defer daemonClient.Close()
		result, err := runToResult(ctx, test, dt)
		dt.change(func(state *DeviceTestState) {
			state.IsRunning, state.Result = false, result
			if err != nil {
				state.Error = err.Error()
			}
		})
	}()
	return nil
}

// runToResult runs the test and keeps its result; nil when it was stopped.
func runToResult(ctx context.Context, test *devicetest.Test, dt *deviceTest) (*devicetest.Result, error) {
	if err := test.Run(ctx, dt); err != nil || !test.IsComplete() {
		return nil, err
	}
	result, err := test.Result()
	if err != nil {
		return nil, err
	}
	return &result, result.Save()
}

// finish stops the test and waits for the settings to go back; the window
// is gone, so nothing is sent to it.
func (dt *deviceTest) finish() {
	dt.mu.Lock()
	dt.emit = func(DeviceTestState) {}
	stop, done := dt.stop, dt.done
	dt.mu.Unlock()
	if stop == nil {
		return
	}
	stop()
	select {
	case <-done:
	case <-time.After(putBackLimit):
	}
}

// ---- bound to the frontend -------------------------------------------------

// PlanDeviceTest lists the checks for this laptop, or why the test cannot
// run now; it changes nothing.
func (a *App) PlanDeviceTest() ([]devicetest.Check, error) {
	daemonClient, err := a.client()
	if err != nil {
		return nil, toUIError(err)
	}
	test, err := devicetest.New(daemonClient, nil)
	if err != nil {
		return nil, toUIError(err)
	}
	return test.Checks(), nil
}

// StartDeviceTest runs it; the "devicetest" event follows. A power-off step
// still waiting gives way to the new test.
func (a *App) StartDeviceTest() error {
	if err := a.AnswerDeviceTestPowerOff(string(devicetest.NoAnswer)); err != nil {
		return err
	}
	return toUIError(a.deviceTest.start(a.isSession))
}

// AnswerDeviceTestPowerOff says whether USB charging worked with the laptop
// off (yes, no or skip), which completes the last result.
func (a *App) AnswerDeviceTestPowerOff(answer string) error {
	daemonClient, err := a.client()
	if err != nil {
		return toUIError(err)
	}
	result, err := a.DeviceTestResult()
	if err != nil || result == nil {
		return err
	}
	return toUIError(result.AnswerPowerOff(daemonClient, devicetest.Answer(answer)))
}

// StopDeviceTest leaves the checks not made yet; the settings go back.
func (a *App) StopDeviceTest() {
	a.deviceTest.mu.Lock()
	defer a.deviceTest.mu.Unlock()
	if a.deviceTest.stop != nil {
		a.deviceTest.stop()
	}
}

// AnswerDeviceTest answers the question on screen: yes, no or skip.
func (a *App) AnswerDeviceTest(answer string) {
	a.deviceTest.mu.Lock()
	defer a.deviceTest.mu.Unlock()
	if a.deviceTest.state.Question == nil {
		return
	}
	select {
	case a.deviceTest.answers <- devicetest.Answer(answer):
	default: // already answered
	}
}

// DeviceTestResult is the user's last complete test of this laptop, from the
// app or from acerctl test; nil when there is none.
func (a *App) DeviceTestResult() (*devicetest.Result, error) {
	daemonClient, err := a.client()
	if err != nil {
		return nil, toUIError(err)
	}
	model, err := daemonClient.Property(client.IfSystem, "Model")
	if err != nil {
		return nil, toUIError(err)
	}
	product, _ := client.PlainMap(model)["product"].(string)
	return devicetest.LoadResult(product), nil
}

// OpenDeviceTestIssue opens the browser on a GitHub issue with the last
// result filled in, and remembers it; nothing is sent until the user submits
// it there.
func (a *App) OpenDeviceTestIssue() error {
	result, err := a.DeviceTestResult()
	if err != nil || result == nil {
		return err
	}
	runtime.BrowserOpenURL(a.ctx, result.IssueURL)
	result.IsReported = true
	return toUIError(result.Save())
}
