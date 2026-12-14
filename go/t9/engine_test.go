package t9

// Port of the round-15 Python unit suite (test_gf3_t9.py): same 21 cases, same expectations.
import "testing"

var D = map[byte]int{'1': 2, '2': 3, '3': 4, '4': 5, '5': 6, '6': 7, '7': 8, '8': 9, '9': 10, '0': 11}

type rig struct {
	e   *Engine
	out []Action
	t   float64
}

func newRig(startMode string) *rig {
	cfg := DefaultConfig()
	if startMode != "" {
		cfg.StartMode = startMode
	}
	r := &rig{}
	r.e = NewEngine(cfg, func(a Action) { r.out = append(r.out, a) })
	return r
}
func (r *rig) pressHG(code int, hold, gap float64) {
	r.e.KeyDown(code, r.t)
	r.t += hold
	r.e.KeyUp(code, r.t)
	r.t += gap
	r.e.Tick(r.t)
}
func (r *rig) press(code int) { r.pressHG(code, 50, 150) }
func (r *rig) digits(s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '*':
			r.press(K["NUMERIC_STAR"])
		case '#':
			r.press(K["NUMERIC_POUND"])
		default:
			r.press(D[s[i]])
		}
	}
}
func (r *rig) wait(ms float64) { r.t += ms; r.e.Tick(r.t) }
func (r *rig) typed() string {
	s := []rune{}
	for _, a := range r.out {
		switch a.Kind {
		case "char":
			s = append(s, a.Char)
		case "bksp":
			if len(s) > 0 {
				s = s[:len(s)-1]
			}
		}
	}
	return string(s)
}
func eq(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

// --- MultiTap
func TestCycleLetters(t *testing.T) { r := newRig("abc"); r.digits("444"); r.wait(900); eq(t, r.typed(), "i") }
func TestCycleWraps(t *testing.T)   { r := newRig("abc"); r.digits("2222"); r.wait(900); eq(t, r.typed(), "a") }
func TestTimeoutCommitSameKey(t *testing.T) {
	r := newRig("abc"); r.digits("2"); r.wait(900); r.digits("2"); r.wait(900); eq(t, r.typed(), "aa")
}
func TestDifferentKeyCommits(t *testing.T) {
	r := newRig("abc"); r.digits("44"); r.digits("555"); r.wait(900); eq(t, r.typed(), "hl")
}
func TestWordHello(t *testing.T) {
	r := newRig("abc")
	r.digits("44"); r.digits("33"); r.digits("555"); r.wait(900); r.digits("555"); r.digits("666"); r.wait(900)
	eq(t, r.typed(), "hello")
}
func TestSpaceAndPunct(t *testing.T) {
	r := newRig("abc"); r.digits("44"); r.digits("0"); r.digits("1"); r.wait(900); eq(t, r.typed(), "h .")
	r2 := newRig("abc"); r2.digits("1111"); r2.wait(900); eq(t, r2.typed(), "!")
}
func TestHoldDigit(t *testing.T) {
	r := newRig("abc"); r.pressHG(D['5'], 700, 150); r.wait(900); eq(t, r.typed(), "5")
	r2 := newRig("abc"); r2.pressHG(D['0'], 700, 150); r2.wait(900); eq(t, r2.typed(), "0")
}
func TestTypeThenReplaceVisibleImmediately(t *testing.T) {
	r := newRig("abc"); r.e.KeyDown(D['3'], 0); eq(t, r.typed(), "d")
}

// --- Modes
func TestModeCycle(t *testing.T) {
	r := newRig(""); seen := []string{r.e.Mode}
	for i := 0; i < 4; i++ {
		r.digits("#"); seen = append(seen, r.e.Mode)
	}
	eq(t, joinS(seen), "Abc,abc,ABC,123,Abc")
}
func TestAbcCapitalizesFirstOnly(t *testing.T) {
	r := newRig("Abc"); r.digits("44"); r.wait(900); r.digits("444"); r.wait(900)
	eq(t, r.typed(), "Hi"); eq(t, r.e.Mode, "abc")
}
func TestABC(t *testing.T) {
	r := newRig("ABC"); r.digits("2"); r.wait(900); r.digits("22"); r.wait(900); eq(t, r.typed(), "AB")
}
func Test123Mode(t *testing.T) { r := newRig("123"); r.digits("2024*"); eq(t, r.typed(), "2024*") }
func TestPoundCommitsPending(t *testing.T) {
	r := newRig("abc"); r.digits("22#"); r.digits("2"); r.wait(900); eq(t, r.typed(), "bA")
}

// --- Star
func TestStarCycle(t *testing.T)      { r := newRig("abc"); r.digits("***"); r.wait(900); eq(t, r.typed(), "@") }
func TestStarThenLetter(t *testing.T) { r := newRig("abc"); r.digits("*"); r.digits("2"); r.wait(900); eq(t, r.typed(), ".a") }

// --- Backspace
func TestBackDeletesPendingFirst(t *testing.T) {
	r := newRig("abc"); r.digits("2"); r.wait(900); r.digits("33"); r.press(K["BACK"]); r.wait(900); eq(t, r.typed(), "a")
}
func TestBackDeletesCommitted(t *testing.T) {
	r := newRig("abc"); r.digits("2"); r.wait(900); r.digits("3"); r.wait(900); r.press(K["BACK"]); r.press(K["BACK"])
	eq(t, r.typed(), "")
}
func TestBackRepeat(t *testing.T) {
	r := newRig("abc"); r.digits("2"); r.wait(900); r.digits("3"); r.wait(900); r.digits("4"); r.wait(900)
	r.e.KeyDown(K["BACK"], r.t); r.e.KeyRepeat(K["BACK"], r.t+300); r.e.KeyUp(K["BACK"], r.t+400)
	eq(t, r.typed(), "a")
}

// --- Roles
func TestOkIsEnterAndCommits(t *testing.T) {
	r := newRig("abc"); r.digits("22"); r.press(K["OK"])
	last := r.out[len(r.out)-1]
	if last.Kind != "key" || last.Code != K["ENTER"] || r.e.Pending != nil {
		t.Fatalf("last=%+v pending=%v", last, r.e.Pending)
	}
}
func TestSoftkeys(t *testing.T) {
	r := newRig(""); r.press(30); r.press(48)
	a, b := r.out[len(r.out)-2], r.out[len(r.out)-1]
	if a.Code != K["F1"] || b.Kind != "ctrl" || b.Char != 'c' {
		t.Fatalf("got %+v %+v", a, b)
	}
}
func TestStatusBar(t *testing.T) { r := newRig("abc"); r.e.KeyDown(D['7'], 0); eq(t, r.e.Status(), "[abc] [p] q r s") }

func joinS(s []string) string {
	o := ""
	for i, x := range s {
		if i > 0 {
			o += ","
		}
		o += x
	}
	return o
}

// --- Go Flip 3 pad mapping (FromPad): right soft = F2, END = backspace
func TestFromPadRightSoftIsCtrlC(t *testing.T) {
	r := newRig("abc")
	r.digits("2")
	r.e.KeyDown(FromPad(158), r.t)
	last := r.out[len(r.out)-1]
	if last.Kind != "ctrl" || last.Char != 'c' || r.e.Pending != nil {
		t.Fatalf("right soft (KEY_BACK) -> %+v pending=%v, want Ctrl-C and a commit", last, r.e.Pending)
	}
}
func TestFromPadEndDeletesPending(t *testing.T) {
	r := newRig("abc")
	r.digits("2"); r.wait(900); r.digits("33")
	r.e.KeyDown(FromPad(14), r.t); r.e.KeyUp(FromPad(14), r.t+50)
	r.wait(900)
	eq(t, r.typed(), "a")
}
