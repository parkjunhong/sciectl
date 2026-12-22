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

var korean2SetToASCII = map[rune]rune{
	// Compatibility Jamo (U+3131..U+3163)
	'ㅂ': 'q', 'ㅃ': 'Q',
	'ㅈ': 'w', 'ㅉ': 'W',
	'ㄷ': 'e', 'ㄸ': 'E',
	'ㄱ': 'r', 'ㄲ': 'R',
	'ㅅ': 't', 'ㅆ': 'T',
	'ㅁ': 'a',
	'ㄴ': 's',
	'ㅇ': 'd',
	'ㄹ': 'f',
	'ㅎ': 'g',
	'ㅋ': 'z',
	'ㅌ': 'x',
	'ㅊ': 'c',
	'ㅍ': 'v',
	'ㅛ': 'y',
	'ㅕ': 'u',
	'ㅑ': 'i',
	'ㅐ': 'o', 'ㅒ': 'O',
	'ㅔ': 'p', 'ㅖ': 'P',
	'ㅗ': 'h',
	'ㅓ': 'j',
	'ㅏ': 'k',
	'ㅣ': 'l',
	'ㅠ': 'b',
	'ㅜ': 'n',
	'ㅡ': 'm',
	// Hangul Jamo (macOS NFD / composition jamo)
	'\u1107': 'q', '\u1108': 'Q',
	'\u110c': 'w', '\u110d': 'W',
	'\u1103': 'e', '\u1104': 'E',
	'\u1100': 'r', '\u1101': 'R',
	'\u1109': 't', '\u110a': 'T',
	'\u1106': 'a',
	'\u1102': 's',
	'\u110b': 'd',
	'\u1105': 'f',
	'\u1112': 'g',
	'\u110f': 'z',
	'\u1110': 'x',
	'\u110e': 'c',
	'\u1111': 'v',
	'\u116d': 'y',
	'\u1167': 'u',
	'\u1163': 'i',
	'\u1162': 'o', '\u1164': 'O',
	'\u1166': 'p', '\u1168': 'P',
	'\u1169': 'h',
	'\u1165': 'j',
	'\u1161': 'k',
	'\u1175': 'l',
	'\u1172': 'b',
	'\u116e': 'n',
	'\u1173': 'm',
}

const (
	hangulSyllableBase = 0xAC00
	hangulSyllableEnd  = 0xD7A3
	hangulJungCount    = 21
	hangulJongCount    = 28
)

// hangulChoseongToASCII maps standard 2-bulsik choseong index (0..18) to ASCII key.
var hangulChoseongToASCII = [19]rune{
	'r', 'R', 's', 'e', 'E', 'f', 'a', 'q', 'Q', 't',
	'T', 'd', 'w', 'W', 'c', 'z', 'x', 'v', 'g',
}

// NormalizeRune converts Korean 2-bulsik jamo, precomposed Hangul syllables
// (via leading choseong fallback), and fullwidth ASCII characters to ASCII equivalents.
func NormalizeRune(r rune) rune {
	if mapped, ok := korean2SetToASCII[r]; ok {
		return mapped
	}
	// Precomposed Hangul syllables (U+AC00..U+D7A3): fall back to leading choseong key.
	if r >= hangulSyllableBase && r <= hangulSyllableEnd {
		sIdx := int(r - hangulSyllableBase)
		choIdx := sIdx / (hangulJungCount * hangulJongCount)
		if choIdx >= 0 && choIdx < len(hangulChoseongToASCII) {
			return hangulChoseongToASCII[choIdx]
		}
	}
	// Fullwidth ASCII variants (U+FF01..U+FF5E)
	if r >= 0xFF01 && r <= 0xFF5E {
		return r - 0xFEE0
	}
	return r
}

// MapKey translates a tcell.EventKey into a logical KeyResult.
func MapKey(ev *tcell.EventKey) KeyResult {
	if ev == nil {
		return KeyResult{Action: ActionNone}
	}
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
	case tcell.KeyRune:
		r := NormalizeRune(ev.Rune())
		return mapNormalizedRune(r)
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
