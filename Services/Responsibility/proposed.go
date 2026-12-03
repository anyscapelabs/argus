package Responsibility

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/anyscapelabs/argus/Services/Scheduler/spec"
	"github.com/anyscapelabs/argus/Storage"
)

// CreateProposed starts a responsibility the user approved from a proposal
// (a learned routine or a smart reminder). It deliberately does not require an
// interactive turn: the approval itself is the user's authorization, and the
// goal is fixed by the proposal the user read.
func (s *Service) CreateProposed(ctx context.Context, agentID, title, goal string, criteria []string, schedule spec.Schedule) (Storage.Responsibility, error) {
	done, err := s.enter()
	if err != nil {
		return Storage.Responsibility{}, err
	}
	defer done()
	agentID = strings.TrimSpace(agentID)
	title = strings.TrimSpace(title)
	goal = strings.TrimSpace(goal)
	if agentID == "" || !validText(title, MinTitleLength, 160) || !validText(goal, MinGoalLength, 2000) {
		return Storage.Responsibility{}, errors.New("supply a concrete title and goal")
	}
	if len(criteria) == 0 {
		criteria = []string{"The requested work is done and reported back."}
	}
	if err := schedule.Validate(); err != nil {
		return Storage.Responsibility{}, err
	}
	now := s.now().UnixMilli()
	r := Storage.Responsibility{
		ID:              id("resp_"),
		AgentID:         agentID,
		Title:           title,
		Goal:            goal,
		SuccessCriteria: criteria,
		Status:          Storage.RespActive,
		Progress:        Storage.Progress{Target: 1, Unit: "run"},
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	deadline := now + DefaultDeadlineDays*86400000
	r.DeadlineAt = &deadline
	err = s.db().WithTx(func(tx *sql.Tx) error {
		open, e := Storage.RespList(tx, agentID, "open")
		if e != nil {
			return e
		}
		for _, other := range open {
			if Storage.NormalizeGoal(other.Goal) == Storage.NormalizeGoal(r.Goal) {
				return errors.New("this routine already exists")
			}
		}
		if len(open) >= MaxOpenPerAgent {
			return errors.New("open responsibility limit reached")
		}
		if e = Storage.InsertResponsibility(tx, r); e != nil {
			return e
		}
		t, e := trigger(triggerInput{Type: Storage.TriggerSchedule, Schedule: &schedule}, r.ID, now)
		if e != nil {
			return e
		}
		if e = Storage.AddTrigger(tx, t); e != nil {
			return e
		}
		if e = initialDue(tx, &r, now); e != nil {
			return e
		}
		return Storage.SaveResponsibility(tx, &r, Storage.RespActive)
	})
	if err != nil {
		return Storage.Responsibility{}, err
	}
	s.publish(r, nil)
	return r, nil
}
