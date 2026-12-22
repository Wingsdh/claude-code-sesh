package seshcli

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Wingsdh/cc-sesh/v2/claude/attention"
	"github.com/Wingsdh/cc-sesh/v2/claude/live"
	"github.com/Wingsdh/cc-sesh/v2/model"
	"github.com/Wingsdh/cc-sesh/v2/picker"
	"github.com/Wingsdh/cc-sesh/v2/tmux"
)

func window(session string, index int) *model.TmuxWindowAcrossSessions {
	return &model.TmuxWindowAcrossSessions{SessionName: session, Index: index}
}

func TestBuildStatus_SessionTakesTheMostUrgentWindow(t *testing.T) {
	info := agentSnapshot{
		sessions: map[string]picker.AgentBadge{"a": {CC: true, CX: true}},
		windows:  map[string]picker.AgentBadge{"a:1": {CC: true}, "a:2": {CC: true}, "a:3": {CX: true}},
		states:   map[string]live.Status{"a:1": {Total: 1}, "a:2": {Total: 1, Busy: 1}, "a:3": {Total: 1, Needing: 1}},
	}
	got := buildStatus([]*model.TmuxWindowAcrossSessions{window("a", 1), window("a", 2), nil, window("b", 1), window("a", 3)}, info, nil)

	require.Len(t, got.Sessions, 2)
	assert.Equal(t, statusSession{Name: "a", Status: "waiting", Agents: []string{"cc", "cx"}, Windows: []statusWindow{
		{Index: 1, Status: "idle", Agents: []string{"cc"}}, {Index: 2, Status: "running", Agents: []string{"cc"}}, {Index: 3, Status: "waiting", Agents: []string{"cx"}},
	}}, got.Sessions[0])
	assert.Equal(t, statusSession{Name: "b", Windows: []statusWindow{{Index: 1}}}, got.Sessions[1], "没有 agent 的不写状态")
}

func TestBuildStatus_DoneYieldsToRunningAndWaiting(t *testing.T) {
	flags := map[string]attention.Flag{"a": {}}
	for name, want := range map[string]struct {
		state live.Status
		want  string
	}{
		"空闲":       {live.Status{Total: 1}, "done"},
		"没有 agent": {live.Status{}, "done"},
		"又跑起来了":    {live.Status{Total: 1, Busy: 1}, "running"},
		"子任务在跑":    {live.Status{Total: 1, Subagent: 1}, "running"},
		"在等用户":     {live.Status{Total: 1, Needing: 1}, "waiting"},
	} {
		t.Run(name, func(t *testing.T) {
			got := buildStatus([]*model.TmuxWindowAcrossSessions{window("a", 1)}, agentSnapshot{states: map[string]live.Status{"a:1": want.state}}, flags)
			assert.Equal(t, want.want, got.Sessions[0].Status)
		})
	}
}

func TestBuildStatus_NoWindowsIsAnEmptyListNotNull(t *testing.T) {
	out, err := json.Marshal(buildStatus(nil, agentSnapshot{}, nil))
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":1,"sessions":[]}`, string(out))
}

// 同一目录开两个 window 时，按 cwd 分不清谁在跑，按进程才分得清
func TestAggregateBySession_WindowStateFollowsTheProcess(t *testing.T) {
	mockTmux := &tmux.MockTmux{}
	mockTmux.EXPECT().ListAllPanes().Return([]*model.TmuxPaneAcrossSessions{
		{SessionName: "a", WindowIndex: 1, PanePID: os.Getpid(), PaneCurrentPath: "/tmp/a"},
		{SessionName: "a", WindowIndex: 2, PanePID: 1 << 30, PaneCurrentPath: "/tmp/a"},
	}, nil)
	var info agentSnapshot
	_, ok := aggregateBySession([]live.Instance{{PID: os.Getpid(), Cwd: "/tmp/a", Logical: live.LogicalBusy}}, mockTmux, nil, &info)
	require.True(t, ok)
	assert.Equal(t, live.Status{Total: 1, Busy: 1}, info.states["a:1"])
	assert.True(t, info.states["a:2"].IsEmpty())
}
