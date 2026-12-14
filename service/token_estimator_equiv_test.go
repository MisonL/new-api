package service

import (
	"math"
	"math/rand"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"
)

// estimateTokenReference 是优化前的逐 rune 实现，作为等价性对照基准。
// 除性能外，EstimateToken 的计费语义要求逐值一致，任何修改都必须通过本测试。
func estimateTokenReference(provider Provider, text string) int {
	m := getMultipliers(provider)
	var count float64

	type WordType int
	const (
		None WordType = iota
		Latin
		Number
	)
	currentWordType := None

	for _, r := range text {
		if unicode.IsSpace(r) {
			currentWordType = None
			if r == '\n' || r == '\t' {
				count += m.Newline
			} else {
				count += m.Space
			}
			continue
		}
		if referenceIsCJK(r) {
			currentWordType = None
			count += m.CJK
			continue
		}
		if referenceIsEmoji(r) {
			currentWordType = None
			count += m.Emoji
			continue
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			isNum := unicode.IsNumber(r)
			newType := Latin
			if isNum {
				newType = Number
			}
			if currentWordType == None || currentWordType != newType {
				if newType == Number {
					count += m.Number
				} else {
					count += m.Word
				}
				currentWordType = newType
			}
			continue
		}
		currentWordType = None
		if referenceIsMathSymbol(r) {
			count += m.MathSymbol
		} else if r == '@' {
			count += m.AtSign
		} else if referenceIsURLDelim(r) {
			count += m.URLDelim
		} else {
			count += m.Symbol
		}
	}
	return int(math.Ceil(count)) + m.BasePad
}

func referenceIsCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || (r >= 0x3040 && r <= 0x30FF) || (r >= 0xAC00 && r <= 0xD7A3)
}

func referenceIsEmoji(r rune) bool {
	return (r >= 0x1F300 && r <= 0x1F9FF) ||
		(r >= 0x2600 && r <= 0x26FF) ||
		(r >= 0x2700 && r <= 0x27BF) ||
		(r >= 0x1F600 && r <= 0x1F64F) ||
		(r >= 0x1F900 && r <= 0x1F9FF) ||
		(r >= 0x1FA00 && r <= 0x1FAFF)
}

func referenceIsMathSymbol(r rune) bool {
	mathSymbols := "∑∫∂√∞≤≥≠≈±×÷∈∉∋∌⊂⊃⊆⊇∪∩∧∨¬∀∃∄∅∆∇∝∟∠∡∢°′″‴⁺⁻⁼⁽⁾ⁿ₀₁₂₃₄₅₆₇₈₉₊₋₌₍₎²³¹⁴⁵⁶⁷⁸⁹⁰"
	for _, m := range mathSymbols {
		if r == m {
			return true
		}
	}
	if r >= 0x2200 && r <= 0x22FF {
		return true
	}
	if r >= 0x2A00 && r <= 0x2AFF {
		return true
	}
	if r >= 0x1D400 && r <= 0x1D7FF {
		return true
	}
	return false
}

func referenceIsURLDelim(r rune) bool {
	for _, d := range "/:?&=;#%" {
		if r == d {
			return true
		}
	}
	return false
}

func fixedEstimateCorpus() []string {
	return []string{
		"",
		"hello world 123 abc123 3.5",
		"这是中文，含标点。还有全角符号！",
		"日本語のテキスト、カタカナとひらがな",
		"한국어 텍스트 테스트",
		"sum ∑∫∂√∞≤≥≠≈±×÷ and more ∈∉∋∌ ⊂⊃⊆⊇",
		"superscripts ⁰¹²³⁴⁵⁶⁷⁸⁹ ⁺⁻⁼⁽⁾ⁿ subscripts ₀₁₂₃₄₅₆₇₈₉",
		"emoji 😀🎉👍🏽 selected ☀✦ dingbats ➕➖",
		"URLs https://example.com/a?b=1&c=2#frag user@example.com",
		"math alnum 𝒜𝒷𝐶𝟙𝟚 (U+1D400 range)",
		"tabs\tand\nnewlines\r\n and \v\f vertical",
		"accents café naïve Straße İstanbul",
		"nbsp thin space　ideographic",
		"CJK ext 㐀䶿 鿿 ぀ヿ 가힣",
		"mixed 中文with English混排，数字123和!!!符号###",
		"zero\u0000ctl\u0001chars\u007f",
	}
}

func TestEstimateTokenMatchesReferenceImplementation(t *testing.T) {
	providers := []Provider{OpenAI, Claude, Gemini, Unknown}
	for _, provider := range providers {
		for _, text := range fixedEstimateCorpus() {
			require.Equal(t, estimateTokenReference(provider, text), EstimateToken(provider, text),
				"provider=%s text=%q", provider, text)
		}
	}
}

func TestEstimateTokenMatchesReferenceImplementationRandomized(t *testing.T) {
	// 固定种子，语料覆盖 ASCII、CJK、全角标点、数学符号、emoji、非 ASCII 空格等。
	alphabet := []rune{
		'a', 'Z', '0', '9', ' ', '\n', '\t', '\r', '@', '/', ':', '?', '&', '=', ';', '#', '%',
		'.', ',', '!', '"', '(', ')', '{', '}', '+', '-', '*', '\\', '\'', '~', '`', '^', '$', '|',
		'中', '文', '，', '。', '！', '？', '、', '：', '；', '「', '」', '（', '）',
		'あ', 'ア', '한', '글', '∑', '√', '≤', '⁺', '₀', '²', '°', '′',
		'😀', '🎉', '☀', '➖', 'é', 'ß', 'Đ', ' ', ' ', '　', '\u0001', '\u007f',
	}
	rng := rand.New(rand.NewSource(20261211))
	for i := 0; i < 300; i++ {
		var sb strings.Builder
		n := rng.Intn(400)
		for j := 0; j < n; j++ {
			sb.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		text := sb.String()
		for _, provider := range []Provider{OpenAI, Claude, Gemini} {
			require.Equal(t, estimateTokenReference(provider, text), EstimateToken(provider, text),
				"provider=%s iteration=%d text=%q", provider, i, text)
		}
	}
}

// 任意字节差分：随机生成偏向多字节/非法 UTF-8 的字节串，快路径必须与逐
// rune 参照实现逐值一致（截断续字节、代理区、越界回退等边界全部覆盖）。
func TestEstimateTokenMatchesReferenceOnArbitraryBytes(t *testing.T) {
	rng := rand.New(rand.NewSource(20261212))
	for i := 0; i < 500; i++ {
		n := rng.Intn(200)
		buf := make([]byte, n)
		for j := range buf {
			switch rng.Intn(4) {
			case 0:
				buf[j] = byte(rng.Intn(0x80))
			case 1:
				buf[j] = byte(0x80 + rng.Intn(0x40))
			default:
				buf[j] = byte(0xC0 + rng.Intn(0x40))
			}
		}
		text := string(buf)
		for _, provider := range []Provider{OpenAI, Claude, Gemini} {
			require.Equal(t, estimateTokenReference(provider, text), EstimateToken(provider, text),
				"iteration=%d provider=%s text=%q", i, provider, text)
		}
	}
}
