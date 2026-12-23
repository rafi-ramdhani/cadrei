//go:build !windows

package main

import (
	"regexp"
	"strings"
)

// Code an interpreter runs (python's -c, perl's -e, awk's program, a
// script on python's stdin) that names tmux or cadrei's commands is data
// only when the guard reads the whole of it, and it has one of the few
// shapes the guard knows, each a short list of what the code may be made
// of (plainCode). A note a python heredoc writes, a perl
// edit whose patterns name cadrei answer, or an awk search for tmux has
// one. Anything else is read the strict way, as every word of a program
// the guard doesn't know is: code in more than one place, code with an
// expansion in it, an option the guard doesn't know, an import, a call it
// doesn't know, and every other language.

// interpreter is a program whose code the guard reads this way.
type interpreter struct {
	code   string                 // the letters of the short options that take code as the next word (c, e)
	plain  string                 // the letters of the short options that take no value and load nothing
	values string                 // the letters of the short options that take a value
	stdin  bool                   // with no code or script given, it reads its code on stdin
	inert  func(code string) bool // whether code can run and load nothing
}

var interpreters = map[string]interpreter{
	"python":  {code: "c", plain: "BEIOSbqsuv", stdin: true, inert: pythonInert},
	"python3": {code: "c", plain: "BEIOSbqsuv", stdin: true, inert: pythonInert},
	"perl":    {code: "e", plain: "0123456789anplw", stdin: true, inert: perlInert},
	"awk":     {values: "Fv", inert: awkInert},
	"gawk":    {values: "Fv", inert: awkInert},
	"mawk":    {values: "Fv", inert: awkInert},
	"nawk":    {values: "Fv", inert: awkInert},
}

// interpreterOf is the interpreter a program is, by its name: python3.12
// is python3.
func interpreterOf(name string) (interpreter, bool) {
	if i, ok := interpreters[name]; ok {
		return i, true
	}
	if strings.HasPrefix(name, "python3.") && strings.Trim(name[len("python3."):], "0123456789") == "" {
		return interpreters["python3"], true
	}
	return interpreter{}, false
}

// plainCode finds the code of an interpreter, the program at words[p],
// that is data to the rules about what runs: the index of its code among
// the words after the program (or -1), and whether the heredoc on its
// stdin is such code. It is only when all of this holds:
//
//   - the guard read the whole command line and nothing on it changes
//     what the interpreter gets from the shell (settled), and the
//     interpreter is the command's first word (no variable set for it, no
//     env or other program before it);
//   - its arguments read whole (codeOf): no expansion or pattern in any,
//     only options the guard knows, and code in one place only;
//   - code in an argument comes with no heredoc beside it, and code on
//     stdin is one heredoc the shell expands nothing in;
//   - the code can run and load nothing, by its language's shapes.
func plainCode(c *shCommand, words []shWord, p int, line *lineText) (code int, stdin bool) {
	if p != 0 || len(words) != len(c.words) || !line.settled() {
		return -1, false
	}
	name := wordName(words[p])
	in, _ := interpreterOf(name)
	at, onStdin, ok := codeOf(name, words[p+1:])
	switch {
	case !ok:
	case at >= 0:
		if len(c.input) == 0 && in.inert(words[p+1+at].text) {
			return at, false
		}
	case onStdin:
		if len(c.input) == 1 && c.literal[0] && !c.fromFile && in.inert(c.input[0]) {
			return -1, true
		}
	}
	return -1, false
}

// codeOf reads an interpreter's arguments: which of them is its code (an
// index into args, or -1), and whether its stdin is. ok is false for
// arguments the guard can't read whole: one with an expansion or a
// pattern (which could be another option), an option it doesn't know,
// code joined to its option, an option after the code (a second -e, or
// one that loads code), or a script file.
func codeOf(name string, args []shWord) (code int, stdin, ok bool) {
	in, known := interpreterOf(name)
	if !known {
		return -1, false, false
	}
	for _, a := range args {
		if a.expands || a.pattern {
			return -1, false, false
		}
	}
	awk := in.code == ""
	code = -1
	for i := 0; i < len(args); i++ {
		t := args[i].text
		if code >= 0 || stdin {
			// After the code: the script's own arguments. An option
			// here could be the interpreter's, and perl opens a file
			// argument with a pipe sign as a command, so each is a
			// plain path.
			if strings.HasPrefix(t, "-") || !plainPath.MatchString(t) {
				return -1, false, false
			}
			continue
		}
		switch {
		case t == "-" && in.stdin:
			stdin = true
		case t == "--" && awk && i+1 < len(args):
			code, i = i+1, i+1
		case strings.HasPrefix(t, "--"):
			return -1, false, false
		case strings.HasPrefix(t, "-") && len(t) > 1:
			for j := 1; j < len(t); j++ {
				f := t[j : j+1]
				switch {
				case strings.Contains(in.code, f):
					if j < len(t)-1 || i+1 >= len(args) {
						return -1, false, false // code joined to its option, or none
					}
					code = i + 1
				case name == "perl" && f == "i":
					j = len(t) // the rest is -i's extension
				case strings.Contains(in.values, f):
					if j == len(t)-1 {
						i++ // its value is the next word
					}
					j = len(t)
				case !strings.Contains(in.plain, f):
					return -1, false, false
				}
			}
			if code >= 0 {
				i++ // past the code
			}
		case awk:
			code = i // the first other word is awk's program
		default:
			return -1, false, false // a script file, whose code the guard can't see
		}
	}
	switch {
	case code >= 0:
		return code, false, true
	case in.stdin:
		return -1, true, true
	}
	return -1, false, false
}

// plainPath is a file argument that is nothing but a path.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./~-]+$`)

// perl code the guard reads as data: substitutions (s/a/b/, with no e
// flag, which would run the replacement) and print if /a/, split by ;.
// A pattern or a replacement is made only of plain bytes and of a
// backslash with the byte after it. It holds no $ or @ (perl puts a
// variable's value there, and a subscript on one is code), no backtick,
// and no ( with a ? or a * after it (a pattern's code block is one).
const (
	perlBody      = `(?:\\.|\(+(?:[^?*/\\$@` + "`" + `(]|\\.)|[^/\\$@` + "`" + `(])*\(*`
	perlStatement = `(?:s/` + perlBody + `/` + perlBody + `/[gimsx]*|print\s+(?:if|unless)\s+/` + perlBody + `/[imsx]*)`
)

var perlShape = regexp.MustCompile(`(?s)^\s*(?:` + perlStatement + `\s*;\s*)*` + perlStatement + `\s*;?\s*$`)

func perlInert(code string) bool { return perlShape.MatchString(code) }

// awk code that runs nothing: one pattern, alone or printing fields
// (/a/, /a/ { print $1 }).
var awkShape = regexp.MustCompile(`^\s*/(?:\\.|[^/\\\n])*/\s*(?:\{\s*print(?:\s+\$[0-9]+(?:\s*,\s*\$[0-9]+)*)?\s*;?\s*\})?\s*$`)

func awkInert(code string) bool { return awkShape.MatchString(code) }

// python code the guard reads as data. Past its strings and comments
// (what a string says is data), it is made only of names, numbers and
// punctuation, where: the only calls are the few in pythonCalls, and
// after a dot the few in pythonMethods, which read and write files and
// text and call nothing they're given; a dot is followed by nothing but
// one of pythonMethods, called (so no other attribute is read or set);
// those names are only ever called, so none can be given another meaning;
// and there is no import, def, class or lambda, and no name with __.
var (
	pythonCalls = setOf("open", "print", "len", "str", "int", "repr", "range", "enumerate", "list", "dict", "set", "tuple", "bool", "sum", "any", "all", "zip", "reversed")
	// pythonMethods are called after a dot.
	pythonMethods = setOf("read", "readlines", "write", "writelines", "close", "replace", "split", "splitlines", "join", "strip", "lstrip", "rstrip",
		"startswith", "endswith", "lower", "upper", "find", "rfind", "count", "index", "append", "extend", "insert", "pop", "get", "items", "keys", "values")
	// pythonBefore are the keywords a ( may follow without being a call.
	pythonBefore = setOf("if", "elif", "else", "in", "not", "and", "or", "is", "return", "assert", "while", "for", "with", "del", "yield", "except")
	// pythonNever: what loads or makes code, and open's opener, which it
	// calls.
	pythonNever = setOf("import", "exec", "def", "class", "lambda", "opener")
	// pythonPrefixes are the letters a plain string may start with. An
	// f-string holds code.
	pythonPrefixes = setOf("", "r", "u", "b", "br", "rb")
	// pythonExponent is what may follow the dot of a number (1.e5, 1.j).
	pythonExponent = regexp.MustCompile(`^[eEjJ][0-9]*$`)
)

func pythonInert(code string) bool {
	skeleton, ok := pythonSkeleton(code)
	// ** hands a call keywords by a dict, past the names read here.
	if !ok || strings.Contains(skeleton, "__") || strings.ContainsAny(skeleton, "@`$\\") || strings.Contains(skeleton, ":=") || strings.Contains(skeleton, "**") {
		return false
	}
	// Its tokens: names, numbers, a " for each string, and every other
	// byte alone.
	type token struct {
		text string
		name bool
	}
	var tokens []token
	for i := 0; i < len(skeleton); {
		c := skeleton[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
		case pythonNameByte(c):
			k := i
			for k < len(skeleton) && pythonNameByte(skeleton[k]) {
				k++
			}
			tokens = append(tokens, token{skeleton[i:k], c < '0' || c > '9'})
			i = k
		default:
			tokens = append(tokens, token{skeleton[i : i+1], false})
			i++
		}
	}
	for i, t := range tokens {
		var prev, next token
		if i > 0 {
			prev = tokens[i-1]
		}
		if i+1 < len(tokens) {
			next = tokens[i+1]
		}
		method := prev.text == "."
		switch {
		case t.text == "(":
			// A call, unless it follows nothing that can be called.
			switch {
			case prev.name:
				before := i > 1 && tokens[i-2].text == "."
				if !(before && pythonMethods[prev.text]) && !(!before && (pythonCalls[prev.text] || pythonBefore[prev.text])) {
					return false
				}
			case prev.text != "" && (pythonNameByte(prev.text[0]) || strings.ContainsAny(prev.text, `)]}"`)):
				return false
			}
		case t.text == ".":
			// A dot is a number's, or comes before a method this reads.
			number := func(t token) bool { return t.text != "" && t.text[0] >= '0' && t.text[0] <= '9' }
			if !(next.name && pythonMethods[next.text]) && !number(next) && !(number(prev) && (!next.name || pythonExponent.MatchString(next.text))) {
				return false
			}
		case !t.name:
		case pythonNever[t.text]:
			return false
		case method && pythonMethods[t.text], !method && pythonCalls[t.text]:
			// Only ever called: never set, passed on or given a new meaning.
			if next.text != "(" {
				return false
			}
		}
	}
	return true
}

func pythonNameByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// pythonSkeleton is python code with each plain string as one " and no
// comments. It reports false for code it can't read for certain: an
// f-string or a prefix it doesn't know, a string with no end, a
// backslash outside a string, or a byte outside plain ASCII there (python
// reads other letters as the plain ones they look like).
func pythonSkeleton(code string) (string, bool) {
	var out []byte
	for i := 0; i < len(code); {
		c := code[i]
		switch {
		case c == '#':
			for i < len(code) && code[i] != '\n' {
				i++
			}
		case c == '\'' || c == '"':
			k := len(out)
			for k > 0 && pythonNameByte(out[k-1]) {
				k--
			}
			if !pythonPrefixes[strings.ToLower(string(out[k:]))] {
				return "", false
			}
			out = out[:k]
			quote := code[i : i+1]
			if strings.HasPrefix(code[i:], quote+quote+quote) {
				quote += quote + quote
			}
			j := i + len(quote)
			for !strings.HasPrefix(code[min(j, len(code)):], quote) {
				switch {
				case j >= len(code), code[j] == '\n' && len(quote) == 1:
					return "", false
				case code[j] == '\\':
					j++
				}
				j++
			}
			out = append(out, '"')
			i = j + len(quote)
		case c == '\n' || c == '\t' || c >= ' ' && c < 0x7f && c != '\\':
			out = append(out, c)
			i++
		default:
			return "", false
		}
	}
	return string(out), true
}
