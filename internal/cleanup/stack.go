package cleanup

type CleanupStack struct {
	fns []func()
}

func (c *CleanupStack) Add(f func()) {
	c.fns = append(c.fns, f)
}

func (c *CleanupStack) Run() {
	for i := len(c.fns) - 1; i >= 0; i-- {
		c.fns[i]()
	}
}

func (c *CleanupStack) Reset() {
	c.fns = nil
}
