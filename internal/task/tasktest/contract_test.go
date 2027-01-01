package tasktest_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/domain/storetest"
	"github.com/IniZio/moor/internal/task/tasktest"
)

func TestMemoryPassesTheCopyContract(t *testing.T) {
	storetest.RunCopies(t, func(*testing.T) storetest.CopySubject {
		return storetest.CopySubject{Store: tasktest.NewMemory(), Arm: func(*testing.T, domain.TaskID) {}}
	})
}

func TestMemoryPassesTheKeptProposalContract(t *testing.T) {
	storetest.RunKept(t, func(*testing.T) storetest.KeptSubject {
		return storetest.KeptSubject{Store: tasktest.NewMemory(), Task: func(*testing.T, domain.TaskID) {}}
	})
}

func TestMemoryPassesTheNamedTaskContract(t *testing.T) {
	storetest.RunNamedTasks(t, func(*testing.T) storetest.NamedTaskSubject {
		return storetest.NamedTaskSubject{Store: tasktest.NewMemory(), Session: func(*testing.T, domain.TaskID) {}}
	})
}

func TestMemoryPassesTheBoxContract(t *testing.T) {
	storetest.RunBoxes(t, func(*testing.T) storetest.BoxStore { return tasktest.NewMemory() })
}

func TestMemoryPassesTheStoreContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) storetest.Subject {
		m := tasktest.NewMemory()
		return storetest.Subject{
			Store: m,
			Events: func(_ context.Context, id domain.TaskID) ([]domain.EventRow, error) {
				return m.Events(id), nil
			},
			Page: m.Page,
		}
	})
}
