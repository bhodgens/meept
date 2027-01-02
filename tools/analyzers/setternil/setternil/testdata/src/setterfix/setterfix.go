package setterfix

type Hook interface {
	Run()
}

type Thing struct{}

type Svc struct {
	h Hook
	p *Thing
	n int
}

func (s *Svc) SetHook(h Hook) { s.h = h } // want "setter \\Svc\\.SetHook lacks nil guard for parameter h"

func (s *Svc) SetPtr(p *Thing) { s.p = p } // want "setter \\Svc\\.SetPtr lacks nil guard for parameter p"

func (s *Svc) SetGuarded(h Hook) {
	if h == nil {
		return
	}
	s.h = h
}

func (s *Svc) SetPlain(n int) { s.n = n }

func (x Svc) SetValue(h Hook) {}
