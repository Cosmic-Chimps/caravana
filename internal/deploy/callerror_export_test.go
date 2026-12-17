package deploy

// These let the external test package (nomadtimedout_test.go) reach the unexported helpers that word
// a failed Nomad call.

// CallErrorForTest is d.callError.
func CallErrorForTest(d *Deployer, action string, err error) error { return d.callError(action, err) }

// VariablesErrorForTest is v.error.
func VariablesErrorForTest(v *Variables, action string, err error) error { return v.error(action, err) }
