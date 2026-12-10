package term

// Busy reports whether the shell is running a command; a console PTY does
// not say, so never.
func (p *Proc) Busy() bool { return false }
