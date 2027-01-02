package sandbox

// Check is one result of the isolation's self-test.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Tested is the self-test of one kind of isolation.
type Tested struct {
	Isolation string  `json:"isolation"`
	Used      bool    `json:"used"`              // what programs here get
	Problem   string  `json:"problem,omitempty"` // why it does not work here
	OK        bool    `json:"ok"`
	Checks    []Check `json:"checks,omitempty"`
}
