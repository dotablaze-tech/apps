package handler

import "testing"

func TestFailedStreakReadKeepsStoredHighScore(t *testing.T) {
	fake, sess, _ := setupHandlerTest(t)
	fake.setStreak("g-readfail", streakRow{count: 7, lastUserID: "a", highScore: 50, highUserID: "a"})

	fake.setFailStreakRead(true)
	sendTestMessage(sess, "g-readfail", "b", "meow")
	if row := fake.streak("g-readfail"); row.count != 7 || row.highScore != 50 {
		t.Fatalf("after failed read: stored count=%d highScore=%d, want 7 and 50", row.count, row.highScore)
	}

	fake.setFailStreakRead(false)
	sendTestMessage(sess, "g-readfail", "c", "meow")
	if row := fake.streak("g-readfail"); row.count != 8 || row.highScore != 50 {
		t.Fatalf("after recovery: stored count=%d highScore=%d, want 8 and 50", row.count, row.highScore)
	}
}

func TestResetIsPersisted(t *testing.T) {
	cases := []struct {
		name, guildID, userID, content string
	}{
		{"non-meow", "g-reset-nonmeow", "b", "woof"},
		{"repeat meow", "g-reset-repeat", "a", "meow"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake, sess, _ := setupHandlerTest(t)
			fake.setStreak(c.guildID, streakRow{count: 4, lastUserID: "a", highScore: 9, highUserID: "z"})

			sendTestMessage(sess, c.guildID, c.userID, c.content)

			want := streakRow{count: 0, lastUserID: "", highScore: 9, highUserID: "z"}
			if row := fake.streak(c.guildID); row != want {
				t.Fatalf("stored %+v, want %+v", row, want)
			}
		})
	}
}
