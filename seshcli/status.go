package seshcli

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Wingsdh/cc-sesh/v2/claude/attention"
	"github.com/Wingsdh/cc-sesh/v2/claude/live"
	"github.com/Wingsdh/cc-sesh/v2/lister"
	"github.com/Wingsdh/cc-sesh/v2/model"
	"github.com/Wingsdh/cc-sesh/v2/picker"
)

// statusVersion 随不兼容的字段变化递增，调用方据此判断认不认得。
const statusVersion = 1

type statusReport struct {
	Version  int             `json:"version"`
	Sessions []statusSession `json:"sessions"`
}

type statusSession struct {
	Name string `json:"name"`
	// Status 取各 window 里最要紧的；没有 agent 时为空。
	// done 只出现在 session 上：跑完一轮、用户还没去看。
	Status  string         `json:"status,omitempty"`
	Agents  []string       `json:"agents,omitempty"`
	Windows []statusWindow `json:"windows"`
}

type statusWindow struct {
	Index  int      `json:"index"`
	Status string   `json:"status,omitempty"`
	Agents []string `json:"agents,omitempty"`
}

// NewStatusCommand 把 picker 里看得到的状态原样给别的程序用。
//
// 和打开 picker 一样会对一次账（reconcileAttention）：
// 「跑完没看」靠前后两次观察的差别得出，不记就永远没有。
func NewStatusCommand(base *BaseDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show live Claude Code and Codex state of tmux sessions and windows",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if asJSON, _ := cmd.Flags().GetBool("json"); !asJSON {
				return errors.New("only --json output is supported")
			}
			deps, err := buildDeps(cmd, base)
			if err != nil {
				return err
			}
			if deps.CachingLister != nil {
				defer deps.CachingLister.Wait()
			}
			report, err := collectStatus(deps)
			if err != nil {
				return err
			}
			out, err := json.Marshal(report)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(out))
			return nil
		},
	}
	cmd.Flags().BoolP("json", "j", false, "output as json")
	return cmd
}

func collectStatus(deps *Deps) (statusReport, error) {
	windows, err := deps.Tmux.ListAllWindows()
	if err != nil {
		return statusReport{}, fmt.Errorf("list tmux windows: %w", err)
	}
	sessions, err := deps.Lister.List(lister.ListOptions{Tmux: true})
	if err != nil {
		return statusReport{}, fmt.Errorf("list tmux sessions: %w", err)
	}
	instances, instancesOk := readInstancesOrEmpty(deps.LiveReader)
	var info agentSnapshot
	liveByName, aggregateOk := aggregateBySession(instances, deps.Tmux, deps.CodexReader, &info)
	flags := reconcileAttention(deps.Attention, deps.Tmux, sessions, liveByName, instancesOk && aggregateOk)
	return buildStatus(windows, info, flags), nil
}

func buildStatus(windows []*model.TmuxWindowAcrossSessions, info agentSnapshot, flags map[string]attention.Flag) statusReport {
	report := statusReport{Version: statusVersion, Sessions: []statusSession{}}
	at := map[string]int{}
	totals := map[string]live.Status{}
	for _, w := range windows {
		if w == nil {
			continue
		}
		i, ok := at[w.SessionName]
		if !ok {
			i = len(report.Sessions)
			at[w.SessionName] = i
			report.Sessions = append(report.Sessions, statusSession{Name: w.SessionName, Agents: agentNames(info.sessions[w.SessionName])})
		}
		key := windowAgentKey(w.SessionName, w.Index)
		state := info.states[key]
		mergeLiveStatus(totals, map[string]live.Status{w.SessionName: state})
		report.Sessions[i].Windows = append(report.Sessions[i].Windows, statusWindow{
			Index: w.Index, Status: statusName(state), Agents: agentNames(info.windows[key]),
		})
	}
	for i := range report.Sessions {
		s := &report.Sessions[i]
		s.Status = statusName(totals[s.Name])
		// 又在跑、又在等的，比上一轮跑完要紧
		if _, flagged := flags[s.Name]; flagged && (s.Status == "" || s.Status == "idle") {
			s.Status = "done"
		}
	}
	return report
}

func statusName(s live.Status) string {
	if s.IsEmpty() {
		return ""
	}
	switch s.Severity() {
	case live.LogicalNeedsInput:
		return "waiting"
	case live.LogicalBusy, live.LogicalSubagent:
		return "running"
	default:
		return "idle"
	}
}

func agentNames(b picker.AgentBadge) []string {
	var names []string
	if b.CC {
		names = append(names, "cc")
	}
	if b.CX {
		names = append(names, "cx")
	}
	return names
}
