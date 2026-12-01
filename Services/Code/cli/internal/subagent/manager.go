package subagent

import (
	"sync"
	"time"
)

const MaxSubagents = 10

type Record struct {
	Num       int
	Task      string
	Status    string
	Output    string
	Events    []string
	StartedAt time.Time
	EndedAt   time.Time
	Error     string
}

type Manager struct {
	mu    sync.Mutex
	items []Record
}

func NewManager() *Manager { return &Manager{} }

func (m *Manager) Add(task string) (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.items) >= MaxSubagents {
		return 0, false
	}
	num := len(m.items) + 1
	m.items = append(m.items, Record{Num: num, Task: task, Status: "running", StartedAt: time.Now()})
	return num, true
}

func (m *Manager) Update(num int, fn func(*Record)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.items {
		if m.items[i].Num == num {
			fn(&m.items[i])
			return
		}
	}
}

func (m *Manager) Get(num int) (Record, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.items {
		if r.Num == num {
			return r, true
		}
	}
	return Record{}, false
}

func (m *Manager) List() []Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Record, len(m.items))
	copy(out, m.items)
	return out
}

func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.items)
}
