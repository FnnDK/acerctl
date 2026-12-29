// Package devicetest checks, on the laptop itself, that what acerd offers
// really works: it changes each setting through acerd, measures the result
// or asks the owner what they see, and puts everything back at the end.
// `acerctl test` and the app's Settings share it; each draws the list of
// checks its own way.
package devicetest

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
)

// Daemon is what the checks need of acerd; client.Client is one.
type Daemon interface {
	Property(interfaceName, name string) (dbus.Variant, error)
	Call(interfaceName, method string, out []interface{}, args ...interface{}) error
	WatchSignal(interfaceName, member string) (received <-chan struct{}, stop func(), err error)
}

// Interface is who follows the test: it draws the list and asks the owner.
type Interface interface {
	// Update says that the check at index changed.
	Update(index int, check Check)
	// Ask shows a question and waits for the answer; when ctx ends first
	// (the key was pressed, the test was stopped) it returns NoAnswer.
	Ask(ctx context.Context, question Question) Answer
}

// Status is where a check is.
type Status string

const (
	Pending     Status = "pending"
	Running     Status = "running"
	Passed      Status = "passed"      // measured, or seen by the owner
	Failed      Status = "failed"      // tried, and it does not work
	Unconfirmed Status = "unconfirmed" // the firmware keeps the setting, but nobody saw its effect
	Skipped     Status = "skipped"     // not tried
)

// Check is one line of the list.
type Check struct {
	Area    string   `json:"area"`    // one of Areas, or "restore"
	Kind    string   `json:"kind"`    // what is checked; its name goes by it
	Subject string   `json:"subject"` // the mode, fan or lighting device, "" for the other kinds
	Status  Status   `json:"status"`
	Detail  string   `json:"detail"` // key of the text that explains Status, "" until there is one
	Args    []string `json:"args"`   // values of that text
}

// Question is what the owner is asked during a check.
type Question struct {
	Kind    string   `json:"kind"`
	Subject string   `json:"subject"` // the lighting device, "" for the other kinds
	Args    []string `json:"args"`
	// Answers are the ones besides skipping it. None for something to do, a
	// key to press or the charger to unplug: the test sees it done.
	Answers []Answer `json:"answers"`
}

// Answer is the owner's answer to a Question.
type Answer string

const (
	Yes      Answer = "yes"
	No       Answer = "no"
	NoAnswer Answer = "skip"
)

// Areas are the groups of checks, in the order they run.
// The modes and the battery come last and together, as both may need the
// charger out and in again, and the battery some time.
var Areas = []string{"sensors", "fans", "firmware", "keyboard", "lighting", "keys", "modes", "battery"}

var (
	ErrScenarioActive = errors.New("a scenario is active: leave it first (the test changes what it controls)")
	ErrCalibrating    = errors.New("the battery is calibrating: wait for it to end or stop it first")
)

// waits are how long the checks let the hardware react.
type waits struct {
	poll       time.Duration // between two readings
	gpuWake    time.Duration // a sleeping GPU wakes up within this
	modeHold   time.Duration // a mode has to stay for this long
	keep       time.Duration // a setting has to read back within this
	fanSpinUp  time.Duration // full speed is read after at least this…
	fanReact   time.Duration // …and each fan change shows within this
	chargeStop time.Duration // charging stops within this once the limit is on…
	chargeHold time.Duration // …and stays stopped for this long
	keyPress   time.Duration // the owner presses the key within this
	lightOff   time.Duration // a lighting device stays dark for this
	// acerd changes to the mode of the new power source within this
	sourceChange time.Duration
}

var hardwareWaits = waits{
	poll: 500 * time.Millisecond, gpuWake: 10 * time.Second, modeHold: 2 * time.Second, keep: 3 * time.Second,
	fanSpinUp: 4 * time.Second, fanReact: 12 * time.Second,
	chargeStop: 30 * time.Second, chargeHold: 5 * time.Second, keyPress: 30 * time.Second, lightOff: 3 * time.Second,
	sourceChange: 4 * time.Second,
}

// Test is one run of the checks this laptop's capabilities call for.
type Test struct {
	daemon       Daemon
	waits        waits
	wakeGPU      func()
	capabilities map[string]interface{}
	settings     []*setting
	checks       []Check
	runs         []func(context.Context) outcome // same indexes as checks
	current      int                             // index of the running check
	ui           Interface
	isPartial    bool                   // only some areas were asked for
	modesBefore  map[string]interface{} // the mode before the test on each power source seen
	hasCurrent   bool                   // the battery's current was seen other than 0
	powerOff     *PowerOff              // the owner will shut the laptop down after the test
}

// outcome is how a check ended.
type outcome struct {
	status Status
	detail string
	args   []string
}

func passed(detail string, args ...string) outcome      { return outcome{Passed, detail, args} }
func failed(detail string, args ...string) outcome      { return outcome{Failed, detail, args} }
func unconfirmed(detail string, args ...string) outcome { return outcome{Unconfirmed, detail, args} }
func skipped(detail string, args ...string) outcome     { return outcome{Skipped, detail, args} }

// New lists the checks for this laptop, only those of the given areas when
// there are any. It changes nothing. A state the test could not put back
// is an error: ErrScenarioActive, ErrCalibrating.
func New(daemon Daemon, areas []string) (*Test, error) {
	return newTest(daemon, areas, hardwareWaits)
}

// openTest reads what the laptop offers; the test has no checks yet.
func openTest(daemon Daemon) (*Test, error) {
	property, err := daemon.Property(client.IfSystem, "Capabilities")
	if err != nil {
		return nil, err
	}
	return &Test{daemon: daemon, wakeGPU: wakeNVIDIAGPU, capabilities: client.PlainMap(property), modesBefore: map[string]interface{}{}}, nil
}

func newTest(daemon Daemon, areas []string, waits waits) (*Test, error) {
	test, err := openTest(daemon)
	if err != nil {
		return nil, err
	}
	if active, err := daemon.Property(client.IfScenarios, "Active"); err != nil {
		return nil, err
	} else if active.Value() != "" {
		return nil, ErrScenarioActive
	}
	if isCalibrating, err := daemon.Property(client.IfBattery, "Calibrating"); err != nil {
		return nil, err
	} else if isCalibrating.Value() == true {
		return nil, ErrCalibrating
	}
	test.waits, test.isPartial = waits, len(areas) > 0
	test.addSettings()
	test.plan(areas)
	return test, nil
}

// add appends a check when its area was asked for.
func (t *Test) add(areas []string, area, kind, subject string, run func(context.Context) outcome) {
	if len(areas) > 0 && !slices.Contains(areas, area) {
		return
	}
	t.checks = append(t.checks, Check{Area: area, Kind: kind, Subject: subject, Status: Pending, Args: []string{}})
	t.runs = append(t.runs, run)
}

// Checks returns the list as it is now.
func (t *Test) Checks() []Check { return slices.Clone(t.checks) }

// Run goes through the checks, following ctx: once it ends the checks left
// are skipped. The settings go back to what they were at the start after each
// area and, whatever happened, at the end (the last check).
func (t *Test) Run(ctx context.Context, ui Interface) error {
	t.ui = ui
	if err := t.remember(); err != nil {
		return err
	}
	last := len(t.checks) - 1
	for i := range t.checks {
		t.current = i
		if i > 0 && t.checks[i].Area != t.checks[i-1].Area {
			t.putBack()
		}
		if i == last { // putting the settings back is never skipped
			t.update(i, outcome{status: Running})
			t.update(i, t.runs[i](context.Background()))
			break
		}
		if ctx.Err() == nil {
			t.update(i, outcome{status: Running})
			result := t.runs[i](ctx)
			if ctx.Err() == nil {
				t.update(i, result)
				continue
			}
		}
		t.update(i, skipped("stopped"))
	}
	return nil
}

func (t *Test) update(index int, result outcome) {
	check := &t.checks[index]
	check.Status, check.Detail, check.Args = result.status, result.detail, result.args
	if check.Args == nil {
		check.Args = []string{}
	}
	t.ui.Update(index, *check)
}

// Count is how many checks have a status.
func (t *Test) Count(status Status) int {
	count := 0
	for _, check := range t.checks {
		if check.Status == status {
			count++
		}
	}
	return count
}

// pause waits for duration, or less when ctx ends.
func pause(ctx context.Context, duration time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(duration):
	}
}
