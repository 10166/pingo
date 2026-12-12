package app

import (
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/10166/pingo/internal/core"
)

// State represents the application lifecycle state matching PRD Section 4.1.
type State uint8

const (
	StateIdle State = iota
	StateCapturing
	StateOverlayActive
	StateAnnotating
	StateScrollingCapture
	StateActionCopy
	StateActionSave
	StateActionOCR
	StatePinCreated
)

// String returns the canonical human-readable state name.
func (s State) String() string {
	switch s {
	case StateIdle:
		return "Idle"
	case StateCapturing:
		return "Capturing"
	case StateOverlayActive:
		return "OverlayActive"
	case StateAnnotating:
		return "Annotating"
	case StateScrollingCapture:
		return "ScrollingCapture"
	case StateActionCopy:
		return "ActionCopy"
	case StateActionSave:
		return "ActionSave"
	case StateActionOCR:
		return "ActionOCR"
	case StatePinCreated:
		return "PinCreated"
	default:
		return fmt.Sprintf("Unknown(%d)", uint8(s))
	}
}

var validTransitions = map[State]map[State]bool{
	StateIdle: {
		StateCapturing:  true,
		StatePinCreated: true,
	},
	StateCapturing: {
		StateOverlayActive: true,
		StateIdle:          true,
	},
	StateOverlayActive: {
		StateAnnotating:       true,
		StateScrollingCapture: true,
		StateActionCopy:       true,
		StateActionSave:       true,
		StateActionOCR:        true,
		StatePinCreated:       true,
		StateIdle:             true,
	},
	StateAnnotating: {
		StateOverlayActive:    true,
		StateScrollingCapture: true,
		StateActionCopy:       true,
		StateActionSave:       true,
		StateActionOCR:        true,
		StatePinCreated:       true,
		StateIdle:             true,
	},
	StateScrollingCapture: {
		StateAnnotating: true,
		StateIdle:       true,
	},
	StateActionCopy: {
		StateIdle: true,
	},
	StateActionSave: {
		StateIdle: true,
	},
	StateActionOCR: {
		StateIdle: true,
	},
	StatePinCreated: {
		StateIdle: true,
	},
}

// StateMachineOption configures optional StateMachine behaviors.
type StateMachineOption func(*StateMachine)

// WithFreeMemoryCooldown configures the minimum interval between debug.FreeOSMemory calls.
func WithFreeMemoryCooldown(d time.Duration) StateMachineOption {
	return func(sm *StateMachine) {
		if d >= 0 {
			sm.freeMemCooldown = d
		}
	}
}

// WithFreeMemoryFunc overrides the OS memory release hook (primarily for testing).
func WithFreeMemoryFunc(fn func()) StateMachineOption {
	return func(sm *StateMachine) {
		if fn != nil {
			sm.freeOSMemFn = fn
		}
	}
}

// OnTransitionFunc is invoked after a successful state transition.
type OnTransitionFunc func(from, to State)

// StateMachine enforces PinGo's strict capture/overlay/pin lifecycle and guarantees
// immediate CapturedFrame.Release() cleanup on every exit back to Idle or PinCreated.
type StateMachine struct {
	mu              sync.Mutex
	state           State
	frames          []*core.CapturedFrame
	freeMemCooldown time.Duration
	lastFreeOSMem   time.Time
	freeOSMemFn     func()
	freeMemCalls    atomic.Int64
	listeners       []OnTransitionFunc
}

// NewStateMachine creates a StateMachine starting in StateIdle.
func NewStateMachine(opts ...StateMachineOption) *StateMachine {
	sm := &StateMachine{
		state:           StateIdle,
		freeMemCooldown: 1 * time.Second,
		freeOSMemFn:     debug.FreeOSMemory,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(sm)
		}
	}
	return sm
}

// State returns the current application state.
func (sm *StateMachine) State() State {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return sm.state
}

// CanTransition reports whether transitioning from the current state to `to` is valid.
func (sm *StateMachine) CanTransition(to State) bool {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return isTransitionAllowed(sm.state, to)
}

func isTransitionAllowed(from, to State) bool {
	next, ok := validTransitions[from]
	if !ok {
		return false
	}
	return next[to]
}

// OnTransition registers a callback invoked after every valid state change.
func (sm *StateMachine) OnTransition(fn OnTransitionFunc) {
	if fn == nil {
		return
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.listeners = append(sm.listeners, fn)
}

// AttachFrames registers active captured frames whose backing IOSurface/Metal/pixel memory
// will be released automatically when leaving the screenshot flow.
func (sm *StateMachine) AttachFrames(frames ...*core.CapturedFrame) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for _, f := range frames {
		if f != nil {
			sm.frames = append(sm.frames, f)
		}
	}
}

// ActiveFrameCount returns the number of currently tracked captured frames.
func (sm *StateMachine) ActiveFrameCount() int {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return len(sm.frames)
}

// Transition validates and performs a state transition.
// Transitioning into StateIdle or StatePinCreated releases all attached CapturedFrames
// and triggers a throttled debug.FreeOSMemory() when frames were released.
func (sm *StateMachine) Transition(to State) error {
	sm.mu.Lock()
	from := sm.state
	if !isTransitionAllowed(from, to) {
		sm.mu.Unlock()
		return fmt.Errorf("invalid state transition: %s -> %s", from, to)
	}
	sm.state = to

	var toRelease []*core.CapturedFrame
	var shouldFreeMem bool
	if (to == StateIdle || to == StatePinCreated) && len(sm.frames) > 0 {
		toRelease = sm.frames
		sm.frames = nil
		now := time.Now()
		if sm.lastFreeOSMem.IsZero() || now.Sub(sm.lastFreeOSMem) >= sm.freeMemCooldown {
			sm.lastFreeOSMem = now
			shouldFreeMem = true
		}
	}
	listeners := append([]OnTransitionFunc(nil), sm.listeners...)
	freeFn := sm.freeOSMemFn
	sm.mu.Unlock()

	releaseFrames(toRelease)
	if shouldFreeMem && freeFn != nil {
		freeFn()
		sm.freeMemCalls.Add(1)
	}
	for _, fn := range listeners {
		fn(from, to)
	}
	return nil
}

// ForceResetToIdle unconditionally returns the state machine to StateIdle and releases
// all attached frames (intended for panic recovery or shutdown).
func (sm *StateMachine) ForceResetToIdle() int {
	sm.mu.Lock()
	from := sm.state
	sm.state = StateIdle
	toRelease := sm.frames
	sm.frames = nil
	shouldFree := len(toRelease) > 0
	if shouldFree {
		sm.lastFreeOSMem = time.Now()
	}
	listeners := append([]OnTransitionFunc(nil), sm.listeners...)
	freeFn := sm.freeOSMemFn
	sm.mu.Unlock()

	releaseFrames(toRelease)
	if shouldFree && freeFn != nil {
		freeFn()
		sm.freeMemCalls.Add(1)
	}
	if from != StateIdle {
		for _, fn := range listeners {
			fn(from, StateIdle)
		}
	}
	return len(toRelease)
}

// FreeOSMemoryCallCount returns how many times the throttled memory return hook ran.
func (sm *StateMachine) FreeOSMemoryCallCount() int64 {
	return sm.freeMemCalls.Load()
}

func releaseFrames(frames []*core.CapturedFrame) {
	for i, f := range frames {
		if f != nil {
			f.Release()
			frames[i] = nil
		}
	}
}
