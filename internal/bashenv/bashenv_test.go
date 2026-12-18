package bashenv

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Expectation markers.
const (
	unresolved = "\x00unresolved"
	unsetVar   = "\x00unset"
)

var initialEnv = map[string]string{"HOME": "/home/u", "PATH": "/usr/bin:/bin"}

type parseCase struct {
	name     string
	src      string
	want     map[string]string // value, or unresolved / unsetVar
	warnings int               // expected number of warnings
	anyWarn  bool              // do not check the number of warnings
	noBash   bool              // do not compare with bash (e.g. uses exit)
}

var parseCases = []parseCase{
	{name: "plain assignments", src: `
A=1
export B="two words"
C='single $A'
D="$A-${B}"
E=
F=""
`, want: map[string]string{"A": "1", "B": "two words", "C": "single $A", "D": "1-two words", "E": "", "F": ""}},

	{name: "quoting and escapes", src: `
A=a\ b
B="x\"y\$z\\w\q"
C=$'tab\there\n'
D="multi
line"
E=one\
two
F=$"locale"
G='it'\''s'
`, want: map[string]string{"A": "a b", "B": `x"y$z\w\q`, "C": "tab\there\n", "D": "multi\nline", "E": "onetwo", "F": "locale", "G": "it's"}},

	{name: "comments", src: `
# full line
A=1 # trailing
B=a#b
C="#not"
`, want: map[string]string{"A": "1", "B": "a#b", "C": "#not"}},

	{name: "tilde expansion", src: `
P=~/x
Q=~
R=~/bin:~/sbin
S="~/quoted"
T=a~
U=~"/q"
export V=~/exported
HOME=/other
W=~/after
`, want: map[string]string{"P": "/home/u/x", "Q": "/home/u", "R": "/home/u/bin:/home/u/sbin", "S": "~/quoted",
		"T": "a~", "U": "~/q", "V": "/home/u/exported", "W": "/other/after"}},

	{name: "tilde user is unresolved", src: "A=~root/x\n", want: map[string]string{"A": unresolved}, noBash: true},

	{name: "parameter operators", src: `
EMPTY=
A=${UNSET:-def}
B=${EMPTY:-def}
C=${EMPTY-def}
D=${A:+alt}
E=${UNSET:+alt}
F=${UNSET-$HOME/f}
: ${G:=/g}
H=${G:=other}
I="${UNSET:-"nested quotes"}"
J=${UNSET:-~/j}
K=${EMPTY+set}
`, want: map[string]string{"A": "def", "B": "def", "C": "", "D": "alt", "E": "", "F": "/home/u/f", "G": "/g", "H": "/g",
		"I": "nested quotes", "J": "/home/u/j", "K": "set"}},

	{name: "projdir defaults", src: `
export PROJDIR="${PROJDIR:-$HOME/.config/admingui/billing}"
PROJ_ARTIFACT_DIR=${REPORT_ROOT:-$HOME/Reports}/billing
: "${PROJ_CACHE_DIR:=$HOME/.cache/admingui/billing}"
`, want: map[string]string{"PROJDIR": "/home/u/.config/admingui/billing", "PROJ_ARTIFACT_DIR": "/home/u/Reports/billing",
		"PROJ_CACHE_DIR": "/home/u/.cache/admingui/billing"}},

	{name: "sequencing", src: `
A=1; B=$A
C=1 D=$C
A=0
export A=1 E=$A
F=x
F+=y
G+=new
`, want: map[string]string{"B": "1", "D": "1", "E": "0", "F": "xy", "G": "new"}},

	{name: "unsupported expansions", src: `
A=$(date)
B=` + "`date`" + `
C=$((1+2))
D=$A/x
E=ok
F=${#E}
G=${E%k}
H=$1
I=$$
J=${E:0:1}
K=$F
`, want: map[string]string{"A": unresolved, "B": unresolved, "C": unresolved, "D": unresolved, "E": "ok", "F": unresolved,
		"G": unresolved, "H": unresolved, "I": unresolved, "J": unresolved, "K": unresolved}},

	{name: "side effects in an unresolvable word", src: "A=$(true)${B:=b}\n", want: map[string]string{"A": unresolved, "B": "b"}},

	{name: "conditional lists", src: `
[ -f /nonexistent ] && A=1
true || B=2
C=3 && true
D=4 || true
true &&
E=5
F=6
`, want: map[string]string{"A": unresolved, "B": unresolved, "C": "3", "D": "4", "E": unresolved, "F": "6"}},

	{name: "blocks", src: `
if true; then A=1; fi
if true
then
  B=2
elif false; then C=3
else D=4
fi
for x in 1; do E=5; done
while false; do F=6; done
until true; do G=7; done
{ H=8; }
( I=9 )
case "$PATH" in
  (/usr*) J=10 ;;
  *) K=11 ;;
esac
L=after
`, want: map[string]string{"A": unresolved, "B": unresolved, "C": unresolved, "D": unresolved, "E": unresolved,
		"F": unresolved, "G": unresolved, "H": unresolved, "I": unresolved, "J": unresolved, "K": unresolved, "L": "after"}},

	{name: "functions", src: `
f() { A=1; }
g () {
  B=2
}
function h { C=3; }
function i() { D=4; }
j() ( E=5 )
F=after
`, want: map[string]string{"A": unresolved, "B": unresolved, "C": unresolved, "D": unresolved, "E": unresolved, "F": "after"}},

	{name: "return inside a function does not stop", src: "f() { return 0; }\nA=1\n", want: map[string]string{"A": "1"}, warnings: 0},

	{name: "subshells and pipelines have no effect", src: `
A=1 | cat
B=2 &
wait
echo x | C=3
D=1 env >/dev/null
`, want: map[string]string{"A": unsetVar, "B": unsetVar, "C": unsetVar, "D": unsetVar}},

	{name: "here documents are skipped", src: `
cat <<EOF >/dev/null
A=1
EOF
cat <<-'END' >/dev/null
	B=2
	END
cat > /dev/null << "X"; C=3
D=4
X
E=5
`, want: map[string]string{"A": unsetVar, "B": unsetVar, "C": "3", "D": unsetVar, "E": "5"}},

	{name: "unterminated here document warns", src: "A=1\ncat <<EOF >/dev/null\nB=2\n", want: map[string]string{"A": "1", "B": unsetVar}, warnings: 1},

	{name: "redirections", src: "A=1 2>/dev/null\nB=2 >&2\n", want: map[string]string{"A": "1", "B": "2"}},

	{name: "declare forms", src: `
declare -x A=1
readonly B=2
typeset C=3
export -n D=4
declare -i E=1+1
declare -a F=(1 2)
G=(1 2)
H[0]=x
export I
export "J=quoted"
local K=1
declare -r L=ro
`, want: map[string]string{"A": "1", "B": "2", "C": "3", "D": "4", "E": unresolved, "F": unresolved, "G": unresolved,
		"H": unresolved, "I": unsetVar, "J": "quoted", "K": unsetVar, "L": "ro"}},

	{name: "unset", src: `
A=1
unset A
B=2
unset -v B
C=3
unset -f C
true && unset PATH
`, want: map[string]string{"A": unsetVar, "B": unsetVar, "C": "3", "PATH": unresolved}},

	{name: "unset HOME makes tilde unresolved", src: "unset HOME\nA=~/x\n", want: map[string]string{"A": unresolved}, noBash: true},

	{name: "quoted name is a command", src: "\"A\"=1 2>/dev/null\n", want: map[string]string{"A": unsetVar}},

	{name: "top-level return stops", src: "A=1\nreturn 0\nB=2\n", want: map[string]string{"A": "1", "B": unsetVar}, warnings: 1},

	{name: "conditional return", src: `
A=1
[ -n "$NOPE" ] || return 0
B=2
`, want: map[string]string{"A": "1", "B": unresolved}},

	{name: "source and eval warn", src: `
[ -f /nonexistent ] && source /nonexistent
. /nonexistent 2>/dev/null
eval "X=1"
A=1
`, want: map[string]string{"A": "1"}, warnings: 3},

	{name: "nested and quoted defaults", src: `
A="${UNSET:-~}"
B=${UNSET:-'single $x'}
C="${UNSET:-'kept'}"
D="${UNSET:-\}}"
E=${UNSET:-${ALSO_UNSET:-deep}}
F=${HOME:+${HOME}/f}
G=${UNSET-}
H=\$HOME
I=$ 
J=$HOME$PATH
K="${UNSET:-a b}"
`, want: map[string]string{"A": "~", "B": "single $x", "C": "'kept'", "D": "}", "E": "deep", "F": "/home/u/f", "G": "",
		"H": "$HOME", "I": "$", "J": "/home/u/usr/bin:/bin", "K": "a b"}},

	{name: "misc commands", src: `
! A=1
{ B=2; } 2>/dev/null
export C D=4
E=5 # it's a comment
[[ -d /nonexistent ]] && F=6
case x in a|b) G=7;; esac
H=8
`, want: map[string]string{"A": "1", "B": unresolved, "C": unsetVar, "D": "4", "E": "5", "F": unresolved, "G": unresolved, "H": "8"}},

	{name: "readonly cannot be reassigned", src: "readonly A=1\nA=2 2>/dev/null\nexport A=3 2>/dev/null\nB=after\n",
		want: map[string]string{"A": "1", "B": "after"}, warnings: 2},

	{name: "readonly in other forms", src: `
declare -r A=1
A=2 2>/dev/null
B=1
readonly B
unset B 2>/dev/null
true && readonly C=1
C=2 2>/dev/null
`, want: map[string]string{"A": "1", "B": "1", "C": unresolved}, anyWarn: true},

	{name: "crlf line endings", src: "A=1\r\nB=two\r\n", want: map[string]string{"A": "1\r", "B": "two\r"}, warnings: 1},

	{name: "realistic file", src: `
# billing project
export PROJDIR="$HOME/work/billing/admingui"
PROJ_ARTIFACT_DIR=${REPORT_ROOT:-$HOME/Reports}/billing
export VAULT_TOKEN="$(pass show work/vault-token 2>/dev/null)"
aws_login() { aws sso login --profile billing; }
[ -f ~/.billing.local ] && source ~/.billing.local
export AWS_PROFILE=billing
`, want: map[string]string{"PROJDIR": "/home/u/work/billing/admingui", "PROJ_ARTIFACT_DIR": "/home/u/Reports/billing",
		"VAULT_TOKEN": unresolved, "AWS_PROFILE": "billing"}, warnings: 1, noBash: true},
}

func TestParse(t *testing.T) {
	for _, tc := range parseCases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Parse(tc.src, initialEnv)
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range tc.want {
				v, ok := r.Lookup(name)
				switch {
				case want == unsetVar:
					if ok {
						t.Errorf("%s: want unset, got %+v", name, v)
					}
				case !ok:
					t.Errorf("%s: unset, want %q", name, want)
				case want == unresolved:
					if v.Resolved || v.Reason == "" {
						t.Errorf("%s: want unresolved with a reason, got %+v", name, v)
					}
				case !v.Resolved:
					t.Errorf("%s: unresolved (%s), want %q", name, v.Reason, want)
				case v.Value != want:
					t.Errorf("%s = %q, want %q", name, v.Value, want)
				}
			}
			if !tc.anyWarn && tc.warnings != len(r.Warnings) {
				t.Errorf("got %d warnings %v, want %d", len(r.Warnings), r.Warnings, tc.warnings)
			}
		})
	}
}

// TestParseMatchesBash sources every case in real bash and checks that each value the
// parser claims to know, and each variable it claims is unset, agrees with bash.
func TestParseMatchesBash(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	for _, tc := range parseCases {
		if tc.noBash {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			r, err := Parse(tc.src, initialEnv)
			if err != nil {
				t.Fatal(err)
			}
			check := map[string]bool{}
			for name := range tc.want {
				check[name] = true
			}
			for _, v := range r.Assigned() {
				check[v.Name] = true
			}
			got := sourceInBash(t, bash, tc.src, check)
			for name := range check {
				v, ok := r.Lookup(name)
				bv, bset := got[name]
				switch {
				case ok && !v.Resolved:
					// The parser makes no claim.
				case !ok && bset:
					t.Errorf("%s: parser says unset, bash has %q", name, bv)
				case ok && !bset:
					t.Errorf("%s: parser says %q, bash has it unset", name, v.Value)
				case ok && v.Value != bv:
					t.Errorf("%s: parser says %q, bash says %q", name, v.Value, bv)
				}
			}
		})
	}
}

func sourceInBash(t *testing.T, bash, src string, names map[string]bool) map[string]string {
	t.Helper()
	dir := t.TempDir()
	envFile := filepath.Join(dir, "env")
	outFile := filepath.Join(dir, "out")
	if err := os.WriteFile(envFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	const script = `__ag_out=$1; shift; __ag_file=$1; shift
set -a; . "$__ag_file"; set +a
for __ag_n in "$@"; do
  if [ -n "${!__ag_n+x}" ]; then printf 'S%s=%s\0' "$__ag_n" "${!__ag_n}"; else printf 'U%s\0' "$__ag_n"; fi
done > "$__ag_out"`
	args := []string{"--norc", "--noprofile", "-c", script, "bash", outFile, envFile}
	for n := range names {
		args = append(args, n)
	}
	cmd := exec.Command(bash, args...)
	cmd.Dir = dir
	for k, v := range initialEnv {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run() // some cases end with a non-zero status on purpose
	out, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("bash produced no output: %v\n%s", err, stderr.String())
	}
	got := map[string]string{}
	for rec := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if rest, ok := strings.CutPrefix(rec, "S"); ok {
			k, v, _ := strings.Cut(rest, "=")
			got[k] = v
		}
	}
	return got
}

func TestSyntaxErrors(t *testing.T) {
	for _, tc := range []struct {
		src  string
		line int
	}{
		{"A=1\nB='open\n", 2},
		{"A=\"open\n\n", 1},
		{"A=$(echo\n", 1},
		{"A=${B:-x\n", 1},
		{"A=`x\n", 1},
		{"A=1 >\n", 1},
	} {
		_, err := Parse(tc.src, nil)
		var se *SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("%q: want SyntaxError, got %v", tc.src, err)
			continue
		}
		if se.Line != tc.line {
			t.Errorf("%q: error on line %d, want %d (%v)", tc.src, se.Line, tc.line, se)
		}
	}
}

func TestReasons(t *testing.T) {
	r, err := Parse("V=$(pass show x)\nexport PROJDIR=$V/dir\n", initialEnv)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := r.Lookup("PROJDIR")
	if v.Resolved || v.Line != 2 {
		t.Fatalf("got %+v", v)
	}
	for _, want := range []string{"$V", "command substitution", "line 1"} {
		if !strings.Contains(v.Reason, want) {
			t.Errorf("reason %q does not mention %q", v.Reason, want)
		}
	}
}

func TestAssignedOrder(t *testing.T) {
	r, err := Parse("B=1\nA=2\nC=$(x)\n", map[string]string{"INHERITED": "x"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, v := range r.Assigned() {
		names = append(names, v.Name)
	}
	if got := strings.Join(names, ","); got != "B,A,C" {
		t.Errorf("Assigned() = %s, want B,A,C", got)
	}
}

func TestParseFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(path, []byte("A='unterminated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseFile(path, nil); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("want error naming the file, got %v", err)
	}
	if _, err := ParseFile(filepath.Join(t.TempDir(), "missing"), nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("want ErrNotExist, got %v", err)
	}
}

func TestEnvironMap(t *testing.T) {
	m := EnvironMap([]string{"A=1", "B=x=y", "C=", "junk"})
	if m["A"] != "1" || m["B"] != "x=y" || m["C"] != "" || len(m) != 3 {
		t.Errorf("got %v", m)
	}
}

func FuzzParse(f *testing.F) {
	for _, tc := range parseCases {
		f.Add(tc.src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		r, err := Parse(src, initialEnv)
		if err != nil {
			var se *SyntaxError
			if !errors.As(err, &se) {
				t.Fatalf("non-syntax error: %v", err)
			}
			return
		}
		for _, v := range r.Assigned() {
			if !v.Resolved && v.Reason == "" {
				t.Fatalf("%s unresolved without a reason", v.Name)
			}
		}
	})
}
