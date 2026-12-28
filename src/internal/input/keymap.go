package input

import "github.com/gdamore/tcell/v2"

// Action represents a logical TUI user command mapped from keyboard or mouse events.
type Action int

const (
	ActionNone Action = iota
	ActionQuit
	ActionInterrupt
	ActionCancel
	ActionConfirm
	ActionHelp
	ActionTab1
	ActionTab2
	ActionTab3
	ActionTab4
	ActionTabNext
	ActionTabPrev
	ActionMoveUp
	ActionMoveDown
	ActionPageUp
	ActionPageDown
	ActionHome
	ActionEnd
	ActionMoveLeft
	ActionMoveRight
	ActionResizeLeft
	ActionResizeRight
	ActionToggleSelect
	ActionSelectAll
	ActionUpdate
	ActionDelete
	ActionInstall
	ActionToggleScope
	ActionCycleSort
	ActionCycleSubFilter
	ActionToggleUpdatableOnly
	ActionSearchStart
	ActionRefresh
	ActionDryRun
	ActionRebuild
	ActionSelfUpdate
	ActionCopy
	ActionScrollPreviewUp
	ActionScrollPreviewDown
)

// KeyResult holds the mapped logical action and normalized ASCII rune.
type KeyResult struct {
	Action         Action
	NormalizedRune rune
}

var korean2SetToASCII = map[rune]string{
	// Compatibility Jamo including compound consonants/vowels (U+3131..U+3163)
	'ㄱ': "r", 'ㄲ': "R", 'ㄳ': "rt",
	'ㄴ': "s", 'ㄵ': "sw", 'ㄶ': "sg",
	'ㄷ': "e", 'ㄸ': "E",
	'ㄹ': "f", 'ㄺ': "fr", 'ㄻ': "fa", 'ㄼ': "fq", 'ㄽ': "ft", 'ㄾ': "fx", 'ㄿ': "fv", 'ㅀ': "fg",
	'ㅁ': "a",
	'ㅂ': "q", 'ㅃ': "Q", 'ㅄ': "qt",
	'ㅅ': "t", 'ㅆ': "T",
	'ㅇ': "d",
	'ㅈ': "w", 'ㅉ': "W",
	'ㅊ': "c",
	'ㅋ': "z",
	'ㅌ': "x",
	'ㅍ': "v",
	'ㅎ': "g",
	'ㅏ': "k", 'ㅐ': "o", 'ㅑ': "i", 'ㅒ': "O",
	'ㅓ': "j", 'ㅔ': "p", 'ㅕ': "u", 'ㅖ': "P",
	'ㅗ': "h", 'ㅘ': "hk", 'ㅙ': "ho", 'ㅚ': "hl", 'ㅛ': "y",
	'ㅜ': "n", 'ㅝ': "nj", 'ㅞ': "np", 'ㅟ': "nl", 'ㅠ': "b",
	'ㅡ': "m", 'ㅢ': "ml", 'ㅣ': "l",
	// Hangul Jamo (macOS NFD / composition jamo)
	'\u1100': "r", '\u1101': "R", '\u1102': "s", '\u1103': "e", '\u1104': "E",
	'\u1105': "f", '\u1106': "a", '\u1107': "q", '\u1108': "Q", '\u1109': "t",
	'\u110a': "T", '\u110b': "d", '\u110c': "w", '\u110d': "W", '\u110e': "c",
	'\u110f': "z", '\u1110': "x", '\u1111': "v", '\u1112': "g",
	'\u1161': "k", '\u1162': "o", '\u1163': "i", '\u1164': "O", '\u1165': "j",
	'\u1166': "p", '\u1167': "u", '\u1168': "P", '\u1169': "h", '\u116a': "hk",
	'\u116b': "ho", '\u116c': "hl", '\u116d': "y", '\u116e': "n", '\u116f': "nj",
	'\u1170': "np", '\u1171': "nl", '\u1172': "b", '\u1173': "m", '\u1174': "ml",
	'\u1175': "l",
	'\u11a8': "r", '\u11a9': "R", '\u11aa': "rt", '\u11ab': "s", '\u11ac': "sw",
	'\u11ad': "sg", '\u11ae': "e", '\u11af': "f", '\u11b0': "fr", '\u11b1': "fa",
	'\u11b2': "fq", '\u11b3': "ft", '\u11b4': "fx", '\u11b5': "fv", '\u11b6': "fg",
	'\u11b7': "a", '\u11b8': "q", '\u11b9': "qt", '\u11ba': "t", '\u11bb': "T",
	'\u11bc': "d", '\u11bd': "w", '\u11be': "c", '\u11bf': "z", '\u11c0': "x",
	'\u11c1': "v", '\u11c2': "g",
}

const (
	hangulSyllableBase = 0xAC00
	hangulSyllableEnd  = 0xD7A3
	hangulJungCount    = 21
	hangulJongCount    = 28
)

var (
	hangulChoseongKeys = [19]string{
		"r", "R", "s", "e", "E", "f", "a", "q", "Q", "t",
		"T", "d", "w", "W", "c", "z", "x", "v", "g",
	}
	hangulJungseongKeys = [21]string{
		"k", "o", "i", "O", "j", "p", "u", "P", "h", "hk", "ho",
		"hl", "y", "n", "nj", "np", "nl", "b", "m", "ml", "l",
	}
	hangulJongseongKeys = [28]string{
		"", "r", "R", "rt", "s", "sw", "sg", "e", "f", "fr", "fa", "fq", "ft", "fx", "fv", "fg",
		"a", "q", "qt", "t", "T", "d", "w", "c", "z", "x", "v", "g",
	}
)

// NormalizeShortcutRunes decomposes Korean 2-bulsik jamo, compound jamo, precomposed Hangul
// syllables (U+AC00..U+D7A3), and fullwidth ASCII characters into one or more ASCII key runes
// without touching OS-level IME state.
func NormalizeShortcutRunes(r rune) []rune {
	if r == 0 {
		return nil
	}
	if seq, ok := korean2SetToASCII[r]; ok {
		return []rune(seq)
	}
	if r == '\u3000' {
		return []rune{' '}
	}
	if r >= 0xFF01 && r <= 0xFF5E {
		return []rune{r - 0xFEE0}
	}
	if r >= hangulSyllableBase && r <= hangulSyllableEnd {
		idx := int(r - hangulSyllableBase)
		cho := idx / (hangulJungCount * hangulJongCount)
		jung := (idx % (hangulJungCount * hangulJongCount)) / hangulJongCount
		jong := idx % hangulJongCount
		return []rune(hangulChoseongKeys[cho] + hangulJungseongKeys[jung] + hangulJongseongKeys[jong])
	}
	return []rune{r}
}

// NormalizeRune returns the leading normalized ASCII rune for r.
// For compound jamo or precomposed Hangul syllables, prefer NormalizeShortcutRunes.
func NormalizeRune(r rune) rune {
	runes := NormalizeShortcutRunes(r)
	if len(runes) == 0 {
		return 0
	}
	return runes[0]
}

// MapKeySequence translates a tcell.EventKey into one or more ordered logical KeyResults.
// Precomposed Hangul syllables (e.g. '뵤' -> ['q', 'y']) expand into sequential actions.
func MapKeySequence(ev *tcell.EventKey) []KeyResult {
	if ev == nil {
		return []KeyResult{{Action: ActionNone}}
	}
	if ev.Key() == tcell.KeyRune {
		runes := NormalizeShortcutRunes(ev.Rune())
		if len(runes) == 0 {
			return []KeyResult{{Action: ActionNone}}
		}
		out := make([]KeyResult, 0, len(runes))
		for _, r := range runes {
			out = append(out, mapNormalizedRune(r))
		}
		return out
	}
	return []KeyResult{mapNonRuneKey(ev)}
}

// MapKey translates a tcell.EventKey into a single logical KeyResult.
func MapKey(ev *tcell.EventKey) KeyResult {
	seq := MapKeySequence(ev)
	if len(seq) == 0 {
		return KeyResult{Action: ActionNone}
	}
	return seq[0]
}

func mapNonRuneKey(ev *tcell.EventKey) KeyResult {
	hasShift := (ev.Modifiers() & tcell.ModShift) != 0
	hasCtrl := (ev.Modifiers() & tcell.ModCtrl) != 0

	switch ev.Key() {
	case tcell.KeyCtrlC:
		return KeyResult{Action: ActionInterrupt}
	case tcell.KeyEscape:
		return KeyResult{Action: ActionCancel}
	case tcell.KeyEnter:
		return KeyResult{Action: ActionConfirm}
	case tcell.KeyTab:
		if hasShift {
			return KeyResult{Action: ActionTabPrev}
		}
		return KeyResult{Action: ActionTabNext}
	case tcell.KeyBacktab:
		return KeyResult{Action: ActionTabPrev}
	case tcell.KeyUp:
		return KeyResult{Action: ActionMoveUp}
	case tcell.KeyDown:
		return KeyResult{Action: ActionMoveDown}
	case tcell.KeyPgUp:
		return KeyResult{Action: ActionPageUp}
	case tcell.KeyPgDn:
		return KeyResult{Action: ActionPageDown}
	case tcell.KeyHome:
		return KeyResult{Action: ActionHome}
	case tcell.KeyEnd:
		return KeyResult{Action: ActionEnd}
	case tcell.KeyLeft:
		if hasShift || hasCtrl {
			return KeyResult{Action: ActionResizeLeft}
		}
		return KeyResult{Action: ActionMoveLeft}
	case tcell.KeyRight:
		if hasShift || hasCtrl {
			return KeyResult{Action: ActionResizeRight}
		}
		return KeyResult{Action: ActionMoveRight}
	case tcell.KeyF1:
		return KeyResult{Action: ActionHelp}
	default:
		return KeyResult{Action: ActionNone}
	}
}

func mapNormalizedRune(r rune) KeyResult {
	res := KeyResult{NormalizedRune: r}
	switch r {
	case 'q', 'Q':
		res.Action = ActionQuit
	case '?':
		res.Action = ActionHelp
	case '1':
		res.Action = ActionTab1
	case '2':
		res.Action = ActionTab2
	case '3':
		res.Action = ActionTab3
	case '4':
		res.Action = ActionTab4
	case 'j':
		res.Action = ActionMoveDown
	case 'k':
		res.Action = ActionMoveUp
	case 'h':
		res.Action = ActionMoveLeft
	case 'l':
		res.Action = ActionMoveRight
	case ' ':
		res.Action = ActionToggleSelect
	case 'a', 'A':
		res.Action = ActionSelectAll
	case 'u':
		res.Action = ActionUpdate
	case 'U':
		res.Action = ActionToggleUpdatableOnly
	case 'd', 'D':
		res.Action = ActionDelete
	case 'i', 'I':
		res.Action = ActionInstall
	case 't', 'T':
		res.Action = ActionToggleScope
	case 's', 'S':
		res.Action = ActionCycleSort
	case 'f', 'F':
		res.Action = ActionCycleSubFilter
	case '/':
		res.Action = ActionSearchStart
	case 'r', 'R':
		res.Action = ActionRefresh
	case 'p', 'P':
		res.Action = ActionDryRun
	case 'b', 'B':
		res.Action = ActionRebuild
	case 'c', 'C':
		res.Action = ActionCopy
	case 'g':
		res.Action = ActionHome
	case 'G':
		res.Action = ActionEnd
	case '[':
		res.Action = ActionScrollPreviewUp
	case ']':
		res.Action = ActionScrollPreviewDown
	case 'y', 'Y':
		res.Action = ActionConfirm
	case 'n', 'N':
		res.Action = ActionCancel
	case 'm', 'M':
		res.Action = ActionSelfUpdate
	default:
		res.Action = ActionNone
	}
	return res
}
