package split

import (
	"context"
	"errors"
	"log"
	"time"
)

// Nigeria has no daylight saving, so a fixed offset is enough.
var lagos = time.FixedZone("WAT", 60*60)

const (
	maxUsersPerInvocation   = 100
	maxRetriesPerInvocation = 50
)

// Scheduler runs the automatic split. It is safe to call as often as you like:
// the one-run-per-pay-cycle rule in the database stops anything running twice.
type Scheduler struct {
	Runner *Runner
	Now    func() time.Time // defaults to time.Now; tests set it
}

type Summary struct {
	Date    string `json:"date"`
	Started int    `json:"started"` // splits started this time
	Skipped int    `json:"skipped"` // due, but nothing to split or not allowed
	Failed  int    `json:"failed"`
	Retried int    `json:"retried"` // unfinished runs checked again
}

// UnsplitPayIns is the money that arrived since the user's last split: the amount a
// new split is based on. Leftovers from earlier splits are never split a second time.
func (r *Runner) UnsplitPayIns(ctx context.Context, userID int64) (int64, error) {
	var total int64
	err := r.DB.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(le.amount), 0)
		 FROM ledger_entries le
		 JOIN accounts a ON a.id = le.account_id
		 WHERE a.user_id = $1 AND a.type = 'collection' AND le.kind = 'pay_in'
		   AND le.created_at > COALESCE(
		         (SELECT MAX(created_at) FROM split_runs WHERE user_id = $1), '-infinity'::timestamptz)`,
		userID).Scan(&total)
	return total, err
}

// RunDue splits for every verified user whose pay day is today, then re-checks unfinished runs.
func (s *Scheduler) RunDue(ctx context.Context) (Summary, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	local := now.In(lagos)
	cycle := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	sum := Summary{Date: cycle.Format("2006-01-02")}

	due, err := s.ids(ctx,
		`SELECT u.id FROM users u
		 JOIN kyc k ON k.user_id = u.id AND k.status = 'verified'
		 WHERE u.pay_day = $1
		   AND EXISTS (SELECT 1 FROM rules r WHERE r.user_id = u.id)
		   AND NOT EXISTS (SELECT 1 FROM split_runs s WHERE s.user_id = u.id AND s.cycle_date = $2)
		 ORDER BY u.id LIMIT $3`,
		local.Day(), cycle, maxUsersPerInvocation)
	if err != nil {
		return sum, err
	}

	for _, id := range due {
		total, err := s.Runner.UnsplitPayIns(ctx, id)
		if err != nil {
			log.Printf("scheduler: user %d: %v", id, err)
			sum.Failed++
			continue
		}
		if total <= 0 {
			sum.Skipped++
			continue
		}
		_, err = s.Runner.Run(ctx, id, cycle, total, "auto")
		switch {
		case err == nil:
			sum.Started++
		case errors.Is(err, ErrAlreadyRan), errors.Is(err, ErrNoRules), errors.Is(err, ErrKYCRequired):
			sum.Skipped++
		default:
			log.Printf("scheduler: user %d: %v", id, err)
			sum.Failed++
		}
	}

	// Runs that ended with an unclear provider answer are checked again here.
	running, err := s.ids(ctx,
		`SELECT id FROM split_runs
		 WHERE status = 'running' AND created_at > now() - interval '7 days'
		 ORDER BY id LIMIT $1`, maxRetriesPerInvocation)
	if err != nil {
		return sum, err
	}
	for _, id := range running {
		if _, err := s.Runner.Retry(ctx, id); err != nil {
			log.Printf("scheduler: retry run %d: %v", id, err)
			sum.Failed++
			continue
		}
		sum.Retried++
	}
	return sum, nil
}

func (s *Scheduler) ids(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := s.Runner.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
