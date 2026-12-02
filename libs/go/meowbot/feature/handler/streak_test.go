package handler

import (
	"fmt"
	"sync"
	"testing"
)

func TestFailedStreakReadKeepsStoredHighScore(t *testing.T) {
	fake, sess, _ := setupHandlerTest(t)
	guildID := newGuildID()
	fake.setStreak(guildID, streakRow{count: 7, lastUserID: "a", highScore: 50, highUserID: "a"})

	fake.setFailStreakRead(true)
	sendTestMessage(sess, guildID, "b", "meow")
	if row := fake.streak(guildID); row.count != 7 || row.highScore != 50 {
		t.Fatalf("after failed read: stored count=%d highScore=%d, want 7 and 50", row.count, row.highScore)
	}

	fake.setFailStreakRead(false)
	sendTestMessage(sess, guildID, "c", "meow")
	if row := fake.streak(guildID); row.count != 8 || row.highScore != 50 {
		t.Fatalf("after recovery: stored count=%d highScore=%d, want 8 and 50", row.count, row.highScore)
	}
}

func TestResetIsPersisted(t *testing.T) {
	cases := []struct {
		name, userID, content string
	}{
		{"non-meow", "b", "woof"},
		{"repeat meow", "a", "meow"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake, sess, _ := setupHandlerTest(t)
			guildID := newGuildID()
			fake.setStreak(guildID, streakRow{count: 4, lastUserID: "a", highScore: 9, highUserID: "z"})

			sendTestMessage(sess, guildID, c.userID, c.content)

			want := streakRow{count: 0, lastUserID: "", highScore: 9, highUserID: "z"}
			if row := fake.streak(guildID); row != want {
				t.Fatalf("stored %+v, want %+v", row, want)
			}
		})
	}
}

func TestConcurrentMeowsCountEveryUserAndPersistInOrder(t *testing.T) {
	fake, sess, _ := setupHandlerTest(t)
	fake.jitter = true
	guildID := newGuildID()

	const users = 50
	var wg sync.WaitGroup
	for n := range users {
		wg.Add(2)
		go func() {
			defer wg.Done()
			sendTestMessage(sess, guildID, fmt.Sprintf("u%d", n), "meow")
		}()
		go func() {
			defer wg.Done()
			if n%2 == 0 {
				runTestCommand(sess, guildID, "count")
			} else {
				runTestCommand(sess, guildID, "highscore")
			}
		}()
	}
	wg.Wait()

	row := fake.streak(guildID)
	if row.count != users || row.highScore != users {
		t.Fatalf("stored count=%d highScore=%d, want %d for both", row.count, row.highScore, users)
	}
}
