# redact

Takes registered secret values out of text a program writes, before anyone reads it.

[![Go reference](https://pkg.go.dev/badge/github.com/birdtable/go-run/redact.svg)](https://pkg.go.dev/github.com/birdtable/go-run/redact)

A `Set` holds the values. `Set.Bytes` and `Set.String` scrub text whole. A `Writer` scrubs a stream as it is
written. Each stretch of text that holds a value becomes `***`.

## Install

```sh
go get github.com/birdtable/go-run/redact
```

## Quick start

```go
s := redact.NewSet(0) // the default cap, DefaultMax values
if err := s.Add(token); err != nil {
	return err // ErrTooShort, ErrTooLong, ErrInvalid or ErrFull; the error holds nothing of the value
}
fmt.Println(s.String("Authorization: Bearer " + token)) // Authorization: Bearer ***

w := redact.NewWriter(os.Stderr, s)
defer w.Close() // only Close writes the held end of the stream
cmd.Stderr = w
```

A `runlog.Log` with `Redact` set scrubs every line before it is written.

## What is taken out

A value is taken out in each of these forms, and in any mix of them:

- as written, and in any letter case, by simple Unicode case folding, so `TOKEN`, `token` and `ToKeN` are all one value, in any script. The dotted capital I (U+0130) and the dotless i (U+0131) are folded as `i` too, though simple folding leaves each alone, since a program that lower- or upper-cases them writes `i` or `I`;
- as base64, in the standard and URL alphabets, padded or not, whole or inside a longer base64 run at any of the three alignments. At most the one partial character at each edge of the run is left;
- with invisible runes put between its characters: format characters (zero-width space and joiners, the word joiner, the byte-order mark, the bidi controls, the soft hyphen, tags), variation selectors, the other default-ignorable code points, the Hangul fillers and the braille blank, and the nonspacing and enclosing combining marks (U+0336);
- split by whitespace, line breaks or control characters, or by a terminal escape sequence, a CSI such as `\x1b[1m`, `ESC` with intermediate bytes and a final one (`ESC ( B`, which `tput sgr0` writes on an xterm), an OSC up to BEL or ST, or a DCS, SOS, PM or APC up to ST (BEL is a byte of their body), with at most 256 bytes of body (a longer or unended one loses only its introducer, and so does an OSC or string form that meets an `ESC` which does not begin ST, as a terminal cancels it, so tmux's passthrough, a DCS with each `ESC` doubled, is read as the sequences inside it).

Taking these out can join two stretches of text that hold no value, as folding `i` with the dotted I does: `resume` and a decomposed `résumé` (the é spelled as e and U+0301) are one form. A precomposed é (U+00E9) is no combining mark, and nothing normalizes, so the two spellings of an accented value are two forms. The cost is one mark where there was no value, never a value missed; the text as written is still matched as it is.

The base64 forms are matched exactly: case changes a base64 string's bytes. Overlapping values, a value inside
another and a value's forms side by side come out as one mark.

## What it promises

- **Text holding no registered value comes back byte for byte.** A nil or empty `Set` changes nothing.
- **A scrub is never longer than its input.** A value has at least 8 bytes (`MinLen`), and the mark has 3, so a log line checked for length before the scrub still fits after it.
- **A stream is caught across writes.** A `Writer` holds back the end of what it was given only while that end could be the start of a value, and writes the rest at once. A value split across any number of writes is caught, and so is a rune split across two.
- **Close marks a held start of 4 bytes or more.** A start of 1 to 3 bytes is written as it is: a 1 to 3 byte prefix of an 8-byte-minimum value is under half of it, and marking every common short ending of a stream would mark ordinary text.
- **The hold is capped** at `HoldCap` (64 KiB of raw text, a value's own bytes included). A value `Add` takes fits half of it however its letters are spelled. A match is written as the mark as soon as it is whole, and only its end that could start another copy stays held, so copies of a value that overlap or sit side by side, however many, never add up in the hold and come out as one mark. Past it, the held text is written as the mark.
- **A Set never gives a value back.** It prints as `redact.Set` with every `fmt` verb, and encoding it as JSON or text is `ErrNotEncodable`. A `Writer` prints as `redact.Writer` with every verb, so the text it holds, which can be a whole value, is never printed with it.

## Scrub first

Scrub text before anything else touches it: before lower-casing, parsing, re-encoding, truncating or any other
transform. The forms above are the ones the scrub knows. A transform can make a form it does not know, and then
the value goes through.

## What it does not take out

- **Other encodings:** hex, percent-encoding (`%41`), and JSON `A` escapes outside `runlog`. `runlog` scrubs each string after decoding it, so escapes in its own lines are caught.
- **The one-rune C1 forms of DCS, SOS, PM and APC** (U+0090, U+0098, U+009E, U+009F), and U+009C (ST) as an end: only U+009B (CSI) and U+009D (OSC) are read whole, so these go as controls, one by one, and a body between them is left in the text.
- **A bare introducer before a value's letter,** such as `ESC [` or `ESC ]` put between two of its characters: the sequence it starts takes the next letter as its end, and the `[` or `]` it leaves stays in the text, so the form is not whole. A lone C1 introducer (U+009B, U+009D) is no miss: it is a control and goes alone as well.
- **A value wider than `MaxLen`,** half of `HoldCap`: `Add` refuses it with `ErrTooLong` when its padded base64, or the value with each letter written as its widest case copy, is longer, since that spelling would not fit inside half of a `Writer`'s hold. Case folding can triple a letter's bytes (the Kelvin sign, U+212A, 3 bytes, folds as `k`), so a value of digits may have 24,573 bytes and one of `k` alone 10,921. Within `MaxLen`, whitespace or invisible runes can still widen a value past the hold, as the last item says.
- **A value under 8 bytes,** once its whitespace, controls and invisible runes are taken out, its combining marks, and its escape sequences, with their bodies, and its letters case-folded: `Add` refuses it with `ErrTooShort`, since a short value would mark ordinary words. A value v0.10.0 took can be refused now: one whose marks or whose sequence's body brought it past 8 bytes, such as a short word with its vowel marks.
- **Probes by code the program does not trust.** A Set is no defence when the stream carries output of such code, a job run from a fork, say: code that writes text into a scrubbed stream and reads what comes out can learn whether its text starts a registered value, from the hold and from the mark Close writes.
- **A value spread across two JSON strings of one `runlog` line.** Each string is scrubbed on its own.
- **The whitespace and invisible runes that open a value in a stream.** A `Writer` writes them before any character of the value reaches it, since whitespace and invisible runes start no value, so a value that begins with them can come out with them before its mark. None of the value's characters show; `Set.Bytes` and `Set.String` mark them with the rest.
- **A value whose text in a stream runs past 64 KiB:** past `HoldCap` the held part is marked and released, and the value's later characters may show. The cap counts the stream's raw bytes, not the value's view. A value spelled at its widest, with nothing between its characters, fits half of it, so only whitespace or invisible runes between its characters widen a value past it: the longest value `Add` takes, with two spaces after each character, is 73,719 bytes in a stream, though its whitespace is under 48 KiB.

## How many values a Set holds

`NewSet(max)` holds at most `max` values. The zero `Set`, and `NewSet(0)`, hold at most `DefaultMax`, 256.
Past the cap, `Add` is `ErrFull`. Each value costs every scrub a little, so a program that adds a value for
each request and never removes one would slow every log line without end. 256 is far more than a program's
own credentials, and `ErrFull` says at once when that is not so. A refused `Add`, for any reason, leaves the
`Set` as it was. `Remove` takes a value out, from the next scrub on. `Add` and `Remove` are safe while other
goroutines scrub.

## Close every Writer

Only `Close` writes the held end of a stream, so a `Writer` that is never closed loses it. `Unclosed()` counts
the Writers the garbage collector found unclosed. A program's tests check that it stays 0.

## Speed

A scrub reads each of the text's views once, whatever the number of values: a 64 KiB line with 100 values
takes about 2 ms on an Apple M5 Pro under load. `budgets.yaml` holds the row.

`go doc github.com/birdtable/go-run/redact` has the rest; every exported name is documented.
`FuzzScrub` is the fuzz target, and its seeds run in every `go test`.

## Built on, adds, configured by

**Built on:** the standard library alone: `unicode`'s range tables and case folding, and `encoding/base64`.

**Adds:** a scrub of the shapes a secret takes in output that a plain `strings.ReplaceAll` misses: case copies, base64 at any offset, invisible runes, split lines and streams.

**Your program configures:** the values, the Set's cap, and where each `Writer` writes.

## Systems

The same on Linux, macOS and Windows: it makes no call to the operating system.
