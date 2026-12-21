package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestStudioInitialReceipt(t *testing.T) {
	old := studioMediaChannelID
	studioMediaChannelID = 33
	t.Cleanup(func() { studioMediaChannelID = old })
	task := model.Task{ChannelId: 33, Group: "studio-video-official", Status: model.TaskStatusNotStart, SubmitTime: 1200}
	task.PrivateData.UpstreamTaskID = "task-A"
	task.Properties.UpstreamModelName = "wan-3.0"
	const body = `{"object":"video","id":"task-A","task_id":"task-A","model":"wan-3.0","status":"unknown","progress":0}`
	check := func(v model.Task, code int, resp string, now int64) bool {
		return studioVideoAwaitingFirstPoll(&v, code, []byte(resp), now)
	}
	for _, s := range []model.TaskStatus{model.TaskStatusNotStart, model.TaskStatusQueued, model.TaskStatusSubmitted} {
		task.Status = s
		require.True(t, check(task, 200, body, 1215))
	}
	for _, pair := range [][2]string{{"unknown", "failed"}, {"unknown", "completed"}, {"task-A", "task-B"}, {"video", "other"}, {"wan-3.0", "happywan"}, {":0}", ":1}"}, {":0}", `:0,"error":{"message":"denied"}}`}} {
		require.False(t, check(task, 200, strings.Replace(body, pair[0], pair[1], 1), 1215))
	}
	require.False(t, check(task, 502, body, 1215))
	require.False(t, check(task, 200, body, 1501))
	require.False(t, check(task, 200, "{}", 1215))
	for _, change := range []func(*model.Task){
		func(v *model.Task) { v.ChannelId = 9 }, func(v *model.Task) { v.Group = "studio-video-ydzy" },
		func(v *model.Task) { v.Status = model.TaskStatusInProgress }, func(v *model.Task) { v.StartTime = 1210 },
		func(v *model.Task) { v.Status = model.TaskStatusFailure }, func(v *model.Task) { v.Status = model.TaskStatusSuccess },
	} {
		v := task
		change(&v)
		require.False(t, check(v, 200, body, 1215))
	}
	studioMediaChannelID = 0
	require.False(t, check(task, 200, body, 1215))
}
