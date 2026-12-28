package accountdb

import (
	"slices"
	"testing"

	"github.com/cplieger/access"
)

// TestListTOTPCursorBounds pins rule 24's strictly-above cursor at its edges:
// a negative cursor lists from the first ID and a cursor at or above maxID
// lists nothing.
func TestListTOTPCursorBounds(t *testing.T) {
	t.Parallel()
	_, a := newAccounts(t)
	u := mustCreateUser(t, a, "alice")
	if err := a.SetTOTP(t.Context(), access.TOTP{UserID: u.ID, CreatedAt: accountsAt, Sealed: "sealed", LastStep: 1}); err != nil {
		t.Fatalf("SetTOTP: %v", err)
	}
	for _, tc := range []struct {
		name  string
		after int64
		want  []int64
	}{
		{"zero", 0, []int64{u.ID}},
		{"negative", -2, []int64{u.ID}},
		{"the smallest int64", -1 << 63, []int64{u.ID}},
		{"the record's own ID", u.ID, []int64{}},
		{"the largest id", maxID, []int64{}},
		{"the largest int64", 1<<63 - 1, []int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := a.ListTOTP(t.Context(), tc.after, 10)
			if err != nil {
				t.Fatalf("ListTOTP: %v", err)
			}
			ids := make([]int64, len(got))
			for i := range got {
				ids[i] = got[i].UserID
			}
			if !slices.Equal(ids, tc.want) {
				t.Errorf("ListTOTP(%d) = %v, want %v", tc.after, ids, tc.want)
			}
		})
	}
}
