package epicreview

// Prerequisites binds the review to the exact check, CI and validation
// receipts available when it was recorded. The CI receipt retains the
// policy and changed paths used to select the requirements.
type Prerequisites struct {
	Checks      map[string]string `json:"checks"`
	CI          string            `json:"ci"`
	Validations map[string]string `json:"validations"`
}
