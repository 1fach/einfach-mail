package calendar

import "testing"

func TestDraftErrorMarksTheRowThatCanFixIt(t *testing.T) {
	for name, tc := range map[string]struct {
		phase composerPhase
		err   draftError
		want  composerFieldRow
	}{
		"missing title":         {phaseInvalidDraft, draftMissingSubject, rowTitle},
		"end before start":      {phaseInvalidDraft, draftInvalidTime, rowEnds},
		"bad reminder":          {phaseEditInvalid, draftInvalidReminder, rowReminder},
		"repeat without a day":  {phaseInvalidDraft, draftRepeatNeedsDay, rowOn},
		"repeat ends too early": {phaseInvalidDraft, draftRepeatEndBeforeStart, rowUntil},
		"unadded attendee":      {phaseInvalidDraft, draftAttendeeNotAdded, rowAttendees},
		"error while editing":   {phaseEditing, draftInvalidTime, rowNone},
	} {
		t.Run(name, func(t *testing.T) {
			c := &composer{phase: tc.phase, draftErr: tc.err}
			if got := c.invalidRow(); got != tc.want {
				t.Errorf("row = %v, want %v", got, tc.want)
			}
		})
	}
}
