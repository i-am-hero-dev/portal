package runnercli

func mayLease(p *keeperPool) bool {
	_, ok := p.startLease()
	return ok
}

func working(l *Loop) int {
	n, _ := l.working()
	return n
}
