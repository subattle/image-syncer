package client

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/AliyunContainerService/image-syncer/pkg/concurrent"
	"github.com/AliyunContainerService/image-syncer/pkg/sync"
	"github.com/AliyunContainerService/image-syncer/pkg/task"
	"github.com/panjf2000/ants/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type chainTask struct {
	depth     int
	completed *atomic.Int64
}

func (t *chainTask) Run() ([]task.Task, string, error) {
	time.Sleep(time.Millisecond)
	t.completed.Add(1)
	if t.depth > 1 {
		return []task.Task{&chainTask{depth: t.depth - 1, completed: t.completed}}, "", nil
	}
	return nil, "", nil
}

func (t *chainTask) GetPrimary() task.Task                  { return nil }
func (t *chainTask) Runnable() bool                         { return true }
func (t *chainTask) ReleaseOnce() bool                      { return true }
func (t *chainTask) GetSource() *sync.ImageSource           { return nil }
func (t *chainTask) GetDestination() *sync.ImageDestination { return nil }
func (t *chainTask) String() string                         { return "chainTask" }
func (t *chainTask) Type() task.Type                        { return task.RuleType }

func TestHandleTasksNoDroppedChainedTasks(t *testing.T) {
	c := &Client{
		taskList:    concurrent.NewList(),
		taskCounter: concurrent.NewCounter(0, 0),
	}

	const chains = 20
	const depth = 5
	var completed atomic.Int64

	for i := 0; i < chains; i++ {
		c.taskList.PushBack(&chainTask{depth: depth, completed: &completed})
		c.taskCounter.IncreaseTotal()
	}

	var inFlight atomic.Int64
	notify := make(chan struct{}, 1)

	pool, err := ants.NewPoolWithFunc(4, func(i interface{}) {
		defer func() {
			inFlight.Add(-1)
			select {
			case notify <- struct{}{}:
			default:
			}
		}()

		tTask := i.(task.Task)
		nextTasks, _, err := tTask.Run()
		require.NoError(t, err)
		for _, nt := range nextTasks {
			c.taskList.PushFront(nt)
			c.taskCounter.IncreaseTotal()
		}
	})
	require.NoError(t, err)
	defer pool.Release()

	require.NoError(t, c.handleTasks(pool, &inFlight, notify))
	assert.Equal(t, int64(chains*depth), completed.Load())
}
