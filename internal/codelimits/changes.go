package codelimits

// Changes checks what differs from where HEAD left base. ErrNoBase when there is no base.
func Changes(root, base string) ([]string, error) {
	if err := inputs(root); err != nil {
		return nil, err
	}
	d, err := readDiff(root, base)
	if err != nil {
		return nil, err
	}
	out, err := d.checkComments()
	if err != nil {
		return nil, err
	}
	for _, check := range []func() ([]string, error){d.shrunk, d.skill} {
		more, err := check()
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}
