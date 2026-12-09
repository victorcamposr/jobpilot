package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	"gopkg.in/yaml.v3"
)

// taskName is the Windows Task Scheduler task that runs jobpilot.
const taskName = "jobpilot-run"

// scheduleSettings is the schedule: block of settings.yaml.
type scheduleSettings struct {
	Times []string `yaml:"times"` // local HH:MM; default 09:30 and 15:30
}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func loadScheduleSettings(path string) (scheduleSettings, error) {
	s := scheduleSettings{}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return s, err
	}
	if err == nil {
		var top struct {
			Schedule *scheduleSettings `yaml:"schedule"`
		}
		top.Schedule = &s
		if err := yaml.Unmarshal(data, &top); err != nil {
			return s, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	}
	if len(s.Times) == 0 {
		s.Times = []string{"09:30", "15:30"}
	}
	for _, t := range s.Times {
		if !hhmm.MatchString(t) {
			return s, fmt.Errorf("settings.yaml schedule: time %q is not HH:MM", t)
		}
	}
	return s, nil
}

// openRunLog opens logs/run-YYYY-MM-DD.log in the data dir for appending.
func openRunLog(dir string, day time.Time) (*os.File, error) {
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(logs, "run-"+day.Format("2006-01-02")+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

// cmdScheduled is what the scheduled task runs: jobpilot run, then
// jobpilot inbox --act and jobpilot report, everything written to the
// day's run log.
func cmdScheduled(ctx context.Context, args []string, _ io.Writer) error {
	fs := newFlags("scheduled")
	homeDir := fs.String("home", "", "data dir (JOBPILOT_HOME) for this run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *homeDir != "" {
		if err := os.Setenv("JOBPILOT_HOME", *homeDir); err != nil {
			return err
		}
	}
	dir, err := home()
	if err != nil {
		return err
	}
	logFile, err := openRunLog(dir, time.Now())
	if err != nil {
		return err
	}
	defer logFile.Close()
	fmt.Fprintf(logFile, "\n== scheduled %s\n", time.Now().Format(time.RFC3339))
	// run writes its own output to the same log.
	runErr := cmdRun(ctx, nil, io.Discard)
	if runErr != nil {
		fmt.Fprintf(logFile, "run failed: %v\n", runErr)
	}
	// The replies of companies, read after the run so the report has them,
	// with their confirmation links opened; a failure here (Outlook signed
	// out) never fails the run.
	if err := cmdInbox(ctx, []string{"--act"}, logFile); err != nil {
		fmt.Fprintf(logFile, "inbox failed: %v\n", err)
	}
	if err := cmdReport(ctx, nil, logFile); err != nil {
		fmt.Fprintf(logFile, "report failed: %v\n", err)
		return errors.Join(runErr, err)
	}
	fmt.Fprintf(logFile, "== done %s\n", time.Now().Format(time.RFC3339))
	return runErr
}

func cmdSchedule(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("schedule install|remove|status: %w", errUsage)
	}
	if runtime.GOOS != "windows" {
		return errors.New("schedule uses the Windows Task Scheduler; elsewhere, add `jobpilot scheduled` to cron at the times you want")
	}
	switch args[0] {
	case "install":
		return scheduleInstall(ctx, args[1:], out)
	case "remove":
		cmd := exec.CommandContext(ctx, "schtasks", "/Delete", "/TN", taskName, "/F")
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("schtasks /Delete: %v: %s", err, strings.TrimSpace(string(b)))
		}
		fmt.Fprintf(out, "task %s removed\n", taskName)
		return nil
	case "status":
		return scheduleStatus(ctx, out)
	}
	return fmt.Errorf("schedule %q: %w", args[0], errUsage)
}

func scheduleInstall(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("schedule install")
	exe := fs.String("exe", "", "jobpilot binary the task runs (default: this one)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := home()
	if err != nil {
		return err
	}
	ss, err := loadScheduleSettings(settingsPath(dir))
	if err != nil {
		return err
	}
	bin := *exe
	if bin == "" {
		if bin, err = os.Executable(); err != nil {
			return err
		}
	}
	if bin, err = filepath.Abs(bin); err != nil {
		return err
	}
	if _, err := os.Stat(bin); err != nil {
		return err
	}
	if tmp := os.TempDir(); strings.HasPrefix(strings.ToLower(bin), strings.ToLower(tmp)) {
		fmt.Fprintf(out, "warning: %s is in the temp dir; `go install` the binary and pass --exe\n", bin)
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	conhost := filepath.Join(os.Getenv("SystemRoot"), "System32", "conhost.exe")
	if _, err := os.Stat(conhost); err != nil {
		return fmt.Errorf("conhost.exe, which runs the task without a window: %w", err)
	}
	homeArg := ""
	if os.Getenv("JOBPILOT_HOME") != "" {
		homeArg = dir
	}
	x, err := taskXML(taskSpec{User: u.Username, Conhost: conhost, Exe: bin, Home: homeArg, WorkDir: dir,
		Times: ss.Times, Start: time.Now()})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "jobpilot-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(utf16LE(x)); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "schtasks", "/Create", "/TN", taskName, "/XML", f.Name(), "/F")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks /Create: %v: %s", err, strings.TrimSpace(string(b)))
	}
	fmt.Fprintf(out, "task %s installed: jobpilot run, inbox, then report, every day at %s (only while you are logged on, no window)\n",
		taskName, strings.Join(ss.Times, " and "))
	fmt.Fprintf(out, "log: %s\n", filepath.Join(dir, "logs", "run-<date>.log"))
	return nil
}

// taskSpec is what the task definition needs.
type taskSpec struct {
	User    string // DOMAIN\user the task runs as
	Conhost string // conhost.exe, which hosts the console without a window
	Exe     string // jobpilot binary
	Home    string // --home for the run (empty: the default data dir)
	WorkDir string
	Times   []string // local HH:MM
	Start   time.Time
}

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// taskXML is the Task Scheduler definition: one daily trigger per time,
// interactive token (runs only while the user is logged on, with no stored
// password), a second start ignored while one runs, and the console hosted
// by conhost --headless so no window flashes on the screen.
func taskXML(t taskSpec) (string, error) {
	if len(t.Times) == 0 {
		return "", errors.New("no time to run at")
	}
	args := `--headless "` + t.Exe + `" scheduled`
	if t.Home != "" {
		args += ` --home "` + t.Home + `"`
	}
	var trig strings.Builder
	for _, hm := range t.Times {
		if !hhmm.MatchString(hm) {
			return "", fmt.Errorf("time %q is not HH:MM", hm)
		}
		fmt.Fprintf(&trig, `    <CalendarTrigger>
      <StartBoundary>%sT%s:00</StartBoundary>
      <Enabled>true</Enabled>
      <ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay>
    </CalendarTrigger>
`, t.Start.Format("2006-01-02"), hm)
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>jobpilot: fetch, apply to the best jobs, read company replies, then write the day's report</Description>
    <URI>\` + taskName + `</URI>
  </RegistrationInfo>
  <Triggers>
` + trig.String() + `  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + xmlText(t.User) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>true</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT3H</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + xmlText(t.Conhost) + `</Command>
      <Arguments>` + xmlText(args) + `</Arguments>
      <WorkingDirectory>` + xmlText(t.WorkDir) + `</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`, nil
}

// utf16LE encodes s as UTF-16 little endian with a byte order mark, the
// encoding schtasks /XML reads.
func utf16LE(s string) []byte {
	u := utf16.Encode([]rune(strings.ReplaceAll(s, "\n", "\r\n")))
	b := make([]byte, 2+2*len(u))
	b[0], b[1] = 0xFF, 0xFE
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2+2*i:], c)
	}
	return b
}

// taskInfo is what schedule status reads from PowerShell (its field names
// do not depend on the Windows language, unlike schtasks /Query).
type taskInfo struct {
	State    string `json:"State"`
	Next     string `json:"Next"`
	Last     string `json:"Last"`
	Result   int64  `json:"Result"`
	Triggers string `json:"Triggers"`
	Action   string `json:"Action"`
}

const taskInfoPS = `$ErrorActionPreference='Stop'
$t = Get-ScheduledTask -TaskName '` + taskName + `'
$i = $t | Get-ScheduledTaskInfo
$f = { param($d) if ($d -and $d.Year -gt 2000) { $d.ToString('yyyy-MM-dd HH:mm') } else { '' } }
[pscustomobject]@{
  State = "$($t.State)"
  Next = & $f $i.NextRunTime
  Last = & $f $i.LastRunTime
  Result = [int64]$i.LastTaskResult
  Triggers = ($t.Triggers | ForEach-Object { ([datetime]$_.StartBoundary).ToString('HH:mm') }) -join ', '
  Action = "$($t.Actions[0].Execute) $($t.Actions[0].Arguments)"
} | ConvertTo-Json -Compress`

func scheduleStatus(ctx context.Context, out io.Writer) error {
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", taskInfoPS)
	b, err := cmd.Output()
	if err != nil {
		fmt.Fprintf(out, "task %s is not installed (jobpilot schedule install)\n", taskName)
		return nil
	}
	var ti taskInfo
	if err := json.Unmarshal(bytes.TrimSpace(b), &ti); err != nil {
		return fmt.Errorf("read the task: %w", err)
	}
	fmt.Fprintf(out, "task:      %s (%s)\n", taskName, ti.State)
	fmt.Fprintf(out, "runs at:   %s every day, only while you are logged on\n", ti.Triggers)
	fmt.Fprintf(out, "next run:  %s\n", orDash(ti.Next))
	fmt.Fprintf(out, "last run:  %s (%s)\n", orDash(ti.Last), lastResult(ti.Result))
	fmt.Fprintf(out, "action:    %s\n", ti.Action)
	if dir, err := home(); err == nil {
		fmt.Fprintf(out, "log:       %s\n", filepath.Join(dir, "logs", "run-"+time.Now().Format("2006-01-02")+".log"))
	}
	return nil
}

// lastResult explains the Task Scheduler's last result code.
func lastResult(code int64) string {
	switch code {
	case 0:
		return "ok"
	case 0x41301:
		return "running"
	case 0x41303:
		return "has not run yet"
	case 1:
		return "exit 1: the run failed, see the log"
	}
	return fmt.Sprintf("code 0x%X", code)
}
