package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"acerctl/daemon/client"
	"acerctl/daemon/client/devicetest"
)

const testIntro = `This changes each setting for a moment, measures the result or asks what you
see, and puts everything back at the end, also after Ctrl+C. It takes a few
minutes; the fans get loud for a few seconds, and the battery and display
settings may ask for the administrator password. It also asks you to unplug the
charger and plug it back in; Enter skips any step.
`

func runTestCommand(args []string) error {
	flagSet := flag.NewFlagSet("test", flag.ContinueOnError)
	reportPath := flagSet.String("o", "", "report file (default: acerctl-test-<model>-<date>.txt)")
	hasNoQuestions := flagSet.Bool("no-questions", false, "only what can be measured")
	var areas []string
	for rest := args; ; rest = flagSet.Args()[1:] { // options may come after an area
		if err := flagSet.Parse(rest); err != nil {
			return usageError(err.Error())
		}
		if flagSet.NArg() == 0 {
			break
		}
		area := flagSet.Arg(0)
		if !slices.Contains(devicetest.Areas, area) {
			return newUsageError("test area %q: use %s", area, strings.Join(devicetest.Areas, ", "))
		}
		areas = append(areas, area)
	}
	// SIGHUP and SIGPIPE too: a closed terminal must not leave the settings changed
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	defer stop()

	var input *keyboard // nil: nobody to ask
	if !isJSONOutput {
		if input = openKeyboard(); input != nil {
			defer input.close()
		}
	}
	hasOwner := input != nil && !*hasNoQuestions
	if isOver, err := settlePowerOff(ctx, input, hasOwner, *reportPath); err != nil || isOver {
		return err
	}
	test, err := devicetest.New(daemonClient, areas)
	if err != nil {
		return err
	}
	if len(test.Checks()) == 0 {
		return fmt.Errorf("this laptop offers nothing to test in: %s", strings.Join(areas, ", "))
	}

	if isJSONOutput {
		if err := test.Run(ctx, silentTest{}); err != nil {
			return err
		}
		keepTestResult(test)
		if err := printJSON(test.Checks()); err != nil {
			return err
		}
		return testResult(test)
	}

	view := &testView{checks: test.Checks()}
	if input != nil {
		view.isLive = true
		fmt.Print(testIntro + "\n")
	}
	if hasOwner {
		view.keyboard = input
		if input.ask(ctx, "Start?") != devicetest.Yes {
			return nil
		}
	}
	view.draw()
	if err := test.Run(ctx, view); err != nil {
		return err
	}
	result := keepTestResult(test)
	fmt.Printf("\n%s\n", test.Summary())
	report, err := test.Report()
	if err != nil {
		return err
	}
	if err := writeTestReport(report, test.IssueURL(""), *reportPath); err != nil {
		return err
	}
	if result != nil && result.PowerOff != nil {
		fmt.Printf("\nOne step is left, better before you send it:\n%s\n", strings.Join(wrapText(devicetest.PowerOffSteps, 78), "\n"))
	}
	return testResult(test)
}

// settlePowerOff ends the last test's power-off step, when it has one: after
// the laptop started again it asks what the owner saw, and that is all this
// run does (isOver). Before that, a new test gives the step up.
func settlePowerOff(ctx context.Context, input *keyboard, hasOwner bool, reportPath string) (isOver bool, err error) {
	model, err := daemonClient.Property(client.IfSystem, "Model")
	if err != nil {
		return false, err
	}
	result := devicetest.LoadResult(asString(plainMap(model)["product"]))
	if result == nil || result.PowerOff == nil {
		return false, nil
	}
	if !hasOwner {
		return false, result.AnswerPowerOff(daemonClient, devicetest.NoAnswer)
	}
	if !result.PowerOff.IsDone {
		fmt.Printf("The laptop has not been shut down since the last test, so there is nothing to\nanswer about USB charging yet. To see it work:\n%s\n\n", strings.Join(wrapText(devicetest.PowerOffSteps, 78), "\n"))
		if input.ask(ctx, "Leave that step out and start a new test?") != devicetest.Yes {
			return true, nil
		}
		return false, result.AnswerPowerOff(daemonClient, devicetest.NoAnswer)
	}
	question := devicetest.Question{Kind: "powered_off"}
	answer := input.ask(ctx, question.Text())
	if ctx.Err() != nil {
		return true, nil // asked again the next time
	}
	if err := result.AnswerPowerOff(daemonClient, answer); err != nil {
		return true, err
	}
	fmt.Println("The last test is complete. For a new one, run this again.")
	return true, writeTestReport(result.Report, result.FormURL, reportPath)
}

// keepTestResult leaves a complete result where the app's Settings show it;
// nil when there is none.
func keepTestResult(test *devicetest.Test) *devicetest.Result {
	if !test.IsComplete() {
		return nil
	}
	result, err := test.Result()
	if err == nil {
		err = result.Save()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "acerctl: the app will not show this result: %v\n", err)
		return nil
	}
	return &result
}

func testResult(test *devicetest.Test) error {
	if count := test.Count(devicetest.Failed); count > 0 {
		return fmt.Errorf("%d of the checks failed", count)
	}
	return nil
}

var notInFileName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func writeTestReport(report, formURL, path string) error {
	if path == "" {
		model, err := daemonClient.Property(client.IfSystem, "Model")
		if err != nil {
			return err
		}
		product := strings.Trim(notInFileName.ReplaceAllString(asString(plainMap(model)["product"]), "_"), "_")
		path = fmt.Sprintf("acerctl-test-%s-%s.txt", product, time.Now().Format("20060102-150405"))
	}
	if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
		fmt.Print("\n" + report) // the results are not lost with the file
		return err
	}
	fmt.Printf("\nreport: %s\nTo have this model listed as tested, send it (it has no personal data):\n%s\n", path, formURL)
	return nil
}

// silentTest runs the checks without a list or an owner.
type silentTest struct{}

func (silentTest) Update(int, devicetest.Check) {}
func (silentTest) Ask(context.Context, devicetest.Question) devicetest.Answer {
	return devicetest.NoAnswer
}

// ---- the list --------------------------------------------------------------

const minDetailWidth = 24 // a narrower terminal gets one line per finished check

type testMark struct{ sign, color string }

var testMarks = map[devicetest.Status]testMark{
	devicetest.Pending:     {"·", "2"},
	devicetest.Running:     {"…", "36"},
	devicetest.Passed:      {"✓", "32"},
	devicetest.Failed:      {"✗", "31"},
	devicetest.Unconfirmed: {"?", "33"},
	devicetest.Skipped:     {"–", "2"},
}

// testView shows the list: on a terminal it is redrawn in place as the
// checks go by, elsewhere each check is one line once it ends.
type testView struct {
	mu        sync.Mutex // a check changes its line while a question is open
	checks    []devicetest.Check
	isLive    bool
	keyboard  *keyboard // nil: nobody to ask
	question  string    // shown under the list
	firstLive int       // the checks before it scrolled away for good
	drawn     int       // lines on the screen that the next draw replaces
}

func (tv *testView) Update(index int, check devicetest.Check) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	tv.checks[index] = check
	if tv.isLive {
		tv.draw()
	} else if isTestDone(check) {
		fmt.Println(strings.Join(tv.lines(check, 0), "\n"))
	}
}

func isTestDone(check devicetest.Check) bool {
	return check.Status != devicetest.Pending && check.Status != devicetest.Running
}

func (tv *testView) Ask(ctx context.Context, question devicetest.Question) devicetest.Answer {
	if tv.keyboard == nil {
		return devicetest.NoAnswer
	}
	hint := " [Enter skips]"
	if len(question.Answers) > 0 {
		hint = " [y/n, Enter skips]"
	}
	tv.showQuestion(question.Text() + hint)
	defer tv.showQuestion("")
	return tv.keyboard.readAnswer(ctx, len(question.Answers) > 0)
}

func (tv *testView) showQuestion(text string) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	tv.question = text
	tv.draw()
}

// draw replaces what the last draw left with the list as it is now. What
// does not fit scrolls away: finished checks above, pending ones left out
// below.
func (tv *testView) draw() {
	if !tv.isLive {
		return
	}
	width, height := terminalSize()
	if width < tv.nameWidth()+minDetailWidth+8 {
		width = 0 // too narrow to align: the terminal wraps
	}
	var questionLines []string
	if tv.question != "" {
		questionLines = append([]string{""}, wrapText(tv.question, max(width, 40))...)
	}
	var out strings.Builder
	if tv.drawn > 0 {
		fmt.Fprintf(&out, "\x1b[%dA", tv.drawn)
	}
	out.WriteString("\r\x1b[J")

	var live [][]string
	for _, check := range tv.checks[tv.firstLive:] {
		live = append(live, tv.lines(check, width))
	}
	room := height - 1 - len(questionLines)
	for len(live) > 0 && countLines(live) > room && isTestDone(tv.checks[tv.firstLive]) {
		out.WriteString(strings.Join(live[0], "\n") + "\n")
		live = live[1:]
		tv.firstLive++
	}
	hidden := 0
	if countLines(live) > room {
		for len(live) > 1 && countLines(live) >= room { // one line says how many
			live = live[:len(live)-1]
			hidden++
		}
	}
	tv.drawn = 0
	for _, lines := range live {
		out.WriteString(strings.Join(lines, "\n") + "\n")
		tv.drawn += len(lines)
	}
	if hidden > 0 {
		out.WriteString(colored("2", fmt.Sprintf("    %d more", hidden)) + "\n")
		tv.drawn++
	}
	for _, line := range questionLines {
		out.WriteString(line + "\n")
		tv.drawn++
	}
	fmt.Print(out.String())
}

func countLines(blocks [][]string) int {
	count := 0
	for _, lines := range blocks {
		count += len(lines)
	}
	return count
}

func (tv *testView) nameWidth() int {
	width := 0
	for _, check := range tv.checks {
		width = max(width, len([]rune(check.Name())))
	}
	return width
}

// lines draws a check: mark, name and detail, the detail wrapped in its own
// column when width is known.
func (tv *testView) lines(check devicetest.Check, width int) []string {
	mark := testMarks[check.Status]
	nameWidth := tv.nameWidth()
	details := []string{check.DetailText()}
	if width > 0 {
		details = wrapText(details[0], width-nameWidth-7)
	}
	name := check.Name()
	if check.Status == devicetest.Pending {
		name = colored("2", name)
	}
	padding := strings.Repeat(" ", nameWidth-len([]rune(check.Name())))
	lines := []string{strings.TrimRight(fmt.Sprintf("  %s %s%s  %s", colored(mark.color, mark.sign), name, padding, details[0]), " ")}
	for _, detail := range details[1:] {
		lines = append(lines, strings.Repeat(" ", nameWidth+6)+detail)
	}
	return lines
}

// wrapText breaks text at spaces into lines of at most width columns; never
// empty.
func wrapText(text string, width int) []string {
	lines := []string{""}
	for _, word := range strings.Fields(text) {
		last := &lines[len(lines)-1]
		switch {
		case *last == "":
			*last = word
		case len([]rune(*last))+1+len([]rune(word)) <= width:
			*last += " " + word
		default:
			lines = append(lines, word)
		}
	}
	return lines
}

// colored uses an SGR code on a terminal, unless NO_COLOR is set.
func colored(code, text string) string {
	if os.Getenv("NO_COLOR") != "" || !isTerminal(os.Stdout) {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// ---- the terminal ----------------------------------------------------------

func isTerminal(file *os.File) bool {
	_, err := unix.IoctlGetTermios(int(file.Fd()), unix.TCGETS)
	return err == nil
}

func terminalSize() (width, height int) {
	size, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Col == 0 || size.Row == 0 {
		return 80, 24
	}
	return int(size.Col), int(size.Row)
}

// keyboard reads single keys: answers need no Enter and do not show up in
// the middle of the list.
type keyboard struct {
	keys   chan byte
	before *unix.Termios
}

// openKeyboard returns nil when nobody is at a terminal.
func openKeyboard() *keyboard {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return nil
	}
	descriptor := int(os.Stdin.Fd())
	before, err := unix.IoctlGetTermios(descriptor, unix.TCGETS)
	if err != nil {
		return nil
	}
	single := *before
	single.Lflag &^= unix.ICANON | unix.ECHO
	single.Cc[unix.VMIN], single.Cc[unix.VTIME] = 1, 0
	single.Cc[unix.VSUSP] = 0 // no Ctrl+Z: it would leave a setting changed
	if err := unix.IoctlSetTermios(descriptor, unix.TCSETS, &single); err != nil {
		return nil
	}
	input := &keyboard{keys: make(chan byte), before: before}
	go func() {
		defer close(input.keys)
		buffer := make([]byte, 1)
		for {
			if count, err := os.Stdin.Read(buffer); err != nil || count == 0 {
				return
			}
			input.keys <- buffer[0]
		}
	}()
	return input
}

func (k *keyboard) close() { _ = unix.IoctlSetTermios(int(os.Stdin.Fd()), unix.TCSETS, k.before) }

// ask is a yes or no question outside the list.
func (k *keyboard) ask(ctx context.Context, text string) devicetest.Answer {
	fmt.Print(text + " [y/n] ")
	defer fmt.Print("\n\n")
	return k.readAnswer(ctx, true)
}

// readAnswer waits for Enter, for y or n when isYesNo, or for ctx to end. Keys
// typed before the question do not answer it.
func (k *keyboard) readAnswer(ctx context.Context, isYesNo bool) devicetest.Answer {
	for asked := time.Now(); ; {
		select {
		case <-ctx.Done():
			return devicetest.NoAnswer
		case key, isOpen := <-k.keys:
			switch {
			case !isOpen:
				return devicetest.NoAnswer
			case time.Since(asked) < 50*time.Millisecond:
			case key == '\n' || key == '\r':
				return devicetest.NoAnswer
			case isYesNo && (key == 'y' || key == 'Y'):
				return devicetest.Yes
			case isYesNo && (key == 'n' || key == 'N'):
				return devicetest.No
			}
		}
	}
}
