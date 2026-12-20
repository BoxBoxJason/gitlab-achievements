//proof:target internal/exclusion

package exclusion

import (
	"context"
	"math/rand/v2"
	"testing"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// policyRacingLookup answers bot lookups after running race, which may opt
// the user out or back in meanwhile.
type policyRacingLookup struct {
	race  func(gitlabUserID int64)
	isBot bool
}

func (l *policyRacingLookup) IsBot(_ context.Context, gitlabUserID int64) (bool, error) {
	l.race(gitlabUserID)

	return l.isBot, nil
}

// policyIncoherent returns a user whose row disagrees with its opt-out, or nil.
func policyIncoherent(t *testing.T, conn *gorm.DB) *db.User {
	t.Helper()

	var users []db.User

	conn.Find(&users)

	for _, user := range users {
		if (user.OptedOutAt != nil) != (user.ExcludedReason == string(OptedOut)) {
			return &user
		}
	}

	return nil
}

// TestProofPolicy checks EXCL-1 on Decide over every combination of opt-out,
// configured exclusion and bot, and EXCL-2 and EXCL-3 over random sequences
// of opt-outs, opt-ins and checks, opting out or in during the checks' bot
// lookups: every row's reason agrees with its opt-out.
func TestProofPolicy(t *testing.T) {
	t.Parallel()

	for _, excludeBots := range []bool{false, true} {
		policy, err := NewPolicy(excludeBots, []string{"listed", "7"}, "^pattern")
		if err != nil {
			t.Fatal(err)
		}

		for _, optedOut := range []bool{false, true} {
			for _, name := range []string{"plain", "listed", "patterned", "project_1_bot", "ghost"} {
				for _, id := range []int64{1, 7} {
					for _, isBot := range []bool{false, true} {
						subject := Subject{ID: id, Username: name, IsBot: isBot, OptedOut: optedOut}
						configured := name == "listed" || name == "patterned" || id == 7
						bot := excludeBots && (isBot || name == "project_1_bot" || name == "ghost")

						want := Included

						switch {
						case optedOut:
							want = OptedOut
						case configured:
							want = Configured
						case bot:
							want = Bot
						}

						if got := policy.Decide(subject); got != want {
							t.Fatalf("Decide(%+v) with bots excluded %v is %q, want %q", subject, excludeBots, got, want)
						}
					}
				}
			}
		}
	}

	random := rand.New(rand.NewPCG(45, 46))
	names := []string{"plain", "listed", "project_2_bot", "other"}

	for run := range 60 {
		conn, err := db.Open("sqlite://:memory:")
		if err != nil {
			t.Fatal(err)
		}

		sqlDB, err := conn.DB()
		if err != nil {
			t.Fatal(err)
		}

		sqlDB.SetMaxOpenConns(1)

		err = db.Migrate(conn)
		if err != nil {
			t.Fatal(err)
		}

		policy, err := NewPolicy(random.IntN(2) == 0, []string{"listed"}, "")
		if err != nil {
			t.Fatal(err)
		}

		lookup := &policyRacingLookup{}
		filter := NewFilter(conn, policy, lookup, true)

		toggle := func(gitlabUserID int64) {
			var toggleErr error
			if random.IntN(2) == 0 {
				toggleErr = filter.OptOut(t.Context(), gitlabUserID, names[gitlabUserID])
			} else {
				toggleErr = filter.OptIn(t.Context(), gitlabUserID, names[gitlabUserID])
			}

			if toggleErr != nil {
				t.Fatal(toggleErr)
			}
		}

		for step := range 80 {
			id := random.Int64N(int64(len(names)))
			lookup.isBot = random.IntN(3) == 0
			lookup.race = func(int64) {}

			if random.IntN(2) == 0 {
				lookup.race = toggle
			}

			switch random.IntN(4) {
			case 0:
				toggle(id)
			case 1:
				conn.Model(&db.User{}).Where("git_lab_user_id = ?", id).Update("bot_checked_at", nil)
			default:
				_, err = filter.Check(t.Context(), id, names[id])
				if err != nil {
					t.Fatal(err)
				}
			}

			if user := policyIncoherent(t, conn); user != nil {
				t.Fatalf("run %d, step %d: user %d opted out at %v has reason %q", run, step, user.GitLabUserID, user.OptedOutAt, user.ExcludedReason)
			}
		}
	}
}
