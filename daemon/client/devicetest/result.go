package devicetest

import (
	"fmt"
	"slices"
	"time"

	"acerctl/daemon/client"
	"acerctl/daemon/usercfg"
)

const resultFile = "device-test.json"

// Result is a test that went through every check, kept for the user so that
// the app's Settings can show it later.
type Result struct {
	FinishedAt int64   `json:"finishedAt"` // Unix time in seconds
	Product    string  `json:"product"`
	Version    string  `json:"version"` // of acerctl
	Checks     []Check `json:"checks"`
	Report     string  `json:"report"`
	IssueURL   string  `json:"issueURL"`
	FormURL    string  `json:"formURL"` // the same form without the report
	// IsReported: the issue form was opened. Whether it was submitted there
	// is not known.
	IsReported bool      `json:"isReported"`
	PowerOff   *PowerOff `json:"powerOff"` // still to be answered; nil when there is nothing to
}

// IsComplete says whether every area was tested and nobody stopped it.
func (t *Test) IsComplete() bool {
	return !t.isPartial && !slices.ContainsFunc(t.checks, func(check Check) bool {
		return check.Status == Pending || check.Status == Running || check.Detail == "stopped"
	})
}

// Result sums up a finished test.
func (t *Test) Result() (Result, error) {
	report, err := t.Report()
	if err != nil {
		return Result{}, err
	}
	model, err := t.property(client.IfSystem, "Model")
	if err != nil {
		return Result{}, err
	}
	version, err := t.property(client.IfSystem, "Version")
	if err != nil {
		return Result{}, err
	}
	return Result{
		FinishedAt: time.Now().Unix(), Product: fmt.Sprint(client.PlainMap(model)["product"]), Version: fmt.Sprint(version),
		Checks: t.Checks(), Report: report, IssueURL: t.IssueURL(report), FormURL: t.IssueURL(""), PowerOff: t.powerOff,
	}, nil
}

// Save keeps the result as the user's last one.
func (r Result) Save() error { return usercfg.SaveFile(resultFile, r) }

// LoadResult returns the user's last result on this model; nil when it was
// never tested, or on another laptop (a home directory moves between them).
func LoadResult(product string) *Result {
	var result Result
	if err := usercfg.LoadFile(resultFile, &result); err != nil || result.Product != product || len(result.Checks) == 0 {
		return nil
	}
	if result.PowerOff != nil {
		result.PowerOff.IsDone = result.PowerOff.BootID != bootID()
	}
	return &result
}
