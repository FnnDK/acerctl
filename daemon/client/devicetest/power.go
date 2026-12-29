package devicetest

import (
	"context"

	"acerctl/daemon/client"
)

// The checks that need the charger in or out, or some charge, ask the owner
// for it and go on by themselves once the laptop sees it.

type power struct {
	source  string // "ac" or "battery"
	percent uint32
}

func (t *Test) readPower() power {
	source, _ := t.property(client.IfMode, "PowerSource")
	level, _ := t.property(client.IfMode, "BatteryPercent")
	var now power
	now.source, _ = source.(string)
	now.percent, _ = level.(uint32)
	return now
}

// profileSources are the modes acerd's power rules tie to one source.
var profileSources = map[string]string{"low-power": "battery", "quiet": "ac", "performance": "ac"}

var chargerQuestions = map[string]string{"ac": "plug_charger", "battery": "unplug_charger"}

// needSource has the owner plug or unplug the charger, unless it already is
// so; false when they skip it.
func (t *Test) needSource(ctx context.Context, source string) bool {
	if t.readPower().source == source {
		return true
	}
	t.putBack() // acerd remembers a mode for each source: this one's is left as it was
	question := Question{Kind: chargerQuestions[source], Args: []string{}}
	if !t.awaitPower(ctx, question, "", func(now power) bool { return now.source == source }) {
		return false
	}
	pause(ctx, t.waits.sourceChange)
	t.followPowerSource()
	_, _ = t.sample() // on battery it shows whether the laptop tells the current
	return true
}

// needCharge has the owner leave the charger in until the battery reaches
// percent.
func (t *Test) needCharge(ctx context.Context, percent uint32) bool {
	if t.readPower().percent >= percent {
		return true
	}
	question := Question{Kind: "charge", Args: []string{formatPercent(percent)}}
	return t.awaitPower(ctx, question, "charge_now", func(now power) bool { return now.percent >= percent })
}

// needDischarge has the owner use the laptop on battery until it is below
// percent.
func (t *Test) needDischarge(ctx context.Context, percent uint32) bool {
	if t.readPower().percent < percent {
		return true
	}
	question := Question{Kind: "discharge", Args: []string{formatPercent(percent)}}
	return t.awaitPower(ctx, question, "discharge_now", func(now power) bool { return now.percent < percent })
}

// awaitPower shows the step until the laptop's power is ready; false when the
// owner skips it. The check tells the charge meanwhile with progressDetail,
// when there is one.
func (t *Test) awaitPower(ctx context.Context, question Question, progressDetail string, isReady func(power) bool) bool {
	watchCtx, stopWatching := context.WithCancel(ctx)
	ready, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		shownPercent := ""
		for ; watchCtx.Err() == nil; pause(watchCtx, t.waits.poll) {
			now := t.readPower()
			if isReady(now) {
				close(ready)
				return
			}
			if percent := formatPercent(now.percent); progressDetail != "" && percent != shownPercent {
				shownPercent = percent
				t.update(t.current, outcome{Running, progressDetail, append([]string{percent}, question.Args...)})
			}
		}
	}()
	isDone := t.askFor(ctx, question, ready)
	stopWatching()
	<-watched
	return isDone
}

// askFor shows something for the owner to do until seen says it was done;
// false when they skip it, or ctx ends first.
func (t *Test) askFor(ctx context.Context, question Question, seen <-chan struct{}) bool {
	question.Answers = []Answer{}
	questionCtx, closeQuestion := context.WithCancel(ctx)
	defer closeQuestion()
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		t.ui.Ask(questionCtx, question)
	}()
	isSeen := false
	select {
	case <-seen:
		isSeen = true
	case <-answered:
	}
	closeQuestion()
	<-answered // the interface is done with the question before the next check
	return isSeen
}

// followPowerSource points what the mode was before the test at the present
// source: acerd remembers one for each, and changes to it with the charger.
func (t *Test) followPowerSource() {
	if !t.has("profiles") {
		return
	}
	mode, source := t.setting("mode"), t.readPower().source
	before, isKnown := t.modesBefore[source]
	if !isKnown {
		current, err := mode.read()
		if err != nil {
			return
		}
		t.modesBefore[source], before = current, current
	}
	mode.before = before
}
