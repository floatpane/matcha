# Code Blocks in Email View

When an email contains a block of code, Matcha puts it in a box, writes the language above it and colors the code. This works for Markdown in plain-text emails and for `<pre><code>` in HTML emails. This page explains how it's done and how to add a language.

## How It Looks

```
 ╭──────────────────────────────────╮
 │  GO                              │
 │ func main() {                    │
 │     fmt.Println("hello")         │
 │     return 42                    │
 │ }                                │
 ╰──────────────────────────────────╯
```

Keywords, comments and punctuation use the `accent`, `secondary` and `subtle_text` colors of the theme. The other colors are fixed:

```
strings      #E5C07B
numbers      #D19A66
functions    #61AFEF
types        #56B6C2
constants    #C678DD
```

## Supported Languages

These are the languages, with the names that are recognized in a code block:

```
Go            go
Python        python, py
JavaScript    javascript, js, jsx
TypeScript    typescript, ts, tsx
Rust          rust, rs
C and C++     c, cpp, c++, cc, cxx, h, hpp
Java          java, kotlin, kt, scala, groovy
Ruby          ruby, rb
Bash          bash, sh, shell, zsh
HTML, XML     html, xml, svg
CSS           css, scss, less
JSON          json
YAML          yaml, yml
SQL           sql
Markdown      markdown, md
```

If the language is missing or isn't in this list, the code still gets a box, but no label and no colors.

## How It Works

A code block passes through four parts of Matcha.

If the email is plain text, md4c (`clib/markdown.go`) first turns the Markdown into HTML. A block that starts with three backticks and `go` becomes `<pre><code class="language-go">`. From there on, both kinds of email are treated the same.

### 1. HTML Sanitizer (`internal/htmlsanitizer`)

The sanitizer removes everything from the HTML that could be harmful. It keeps the `class` attribute on `<pre>` and `<code>`, but only if it looks like `language-[a-z0-9+#.]+`. We need that to know the language, and other classes have no business there.

### 2. C HTML Parser (`clib/htmlconv.c`)

When the parser finds a `<pre>`, it collects the text up to `</pre>` without changing the whitespace, and passes it on as an element of the type `HELEM_CODE`. It takes the language from the class of either tag, because md4c puts it on the inner one. Builds without cgo use `clib/htmlconv_nocgo.go`, which does the same with goquery.

### 3. Syntax Highlighter (`view/diffview/diffview.go`)

The highlighter is a small tokenizer that we wrote ourselves, and the [patch view](./patch-email.md) uses it too. Each language has a list of rules in `languageRules()`. A rule is a regular expression and the kind of token it finds. The rules are compiled when a language is first used.

If two rules match the same text, the earlier one wins, so the order matters. That's why comments and strings come first.

Go's regular expressions don't support lookaheads. To color `main` in `main()`, the rule matches the name together with the bracket and only colors the first group. That's what `hlRule.group` is for.

### 4. Rendering (`view/html.go`)

`renderCodeBlock()` removes empty lines at the beginning and the end, calls `diffview.Highlight()`, puts the label on top and draws the box.

## Adding a New Language

Add a `case` to `languageRules()` in `view/diffview/diffview.go`. For PHP, it could look like this:

```go
case "php":
    return []hlRule{
        mustRule(`\/\/[^\n]*|\/\*[\s\S]*?\*\/`, tokComment),
        mustRule(`"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'`, tokString),
        mustRule(`\b(abstract|and|array|as|break|callable|case|catch|class|clone|const|continue|declare|default|do|echo|else|elseif|empty|enddeclare|endfor|endforeach|endif|endswitch|endwhile|extends|final|finally|fn|for|foreach|function|global|if|implements|include|include_once|instanceof|insteadof|interface|isset|list|match|namespace|new|or|print|private|protected|public|readonly|require|require_once|return|static|switch|throw|trait|try|unset|use|var|while|xor|yield)\b`, tokKeyword),
        mustRule(`\b(true|false|null)\b`, tokConstant),
        mustRule(`\b[A-Z][A-Za-z0-9_]*\b`, tokType),
        mustRule(`\b[0-9]+(\.[0-9]+)?\b`, tokNumber),
        funcRule(),
        mustRule(`[{}()\[\];,:.<>=+\-*/%&|^!@?]`, tokPunctuation),
    }
```

Regular expressions are slow in long patches. Rules that are only a list of words, like `\b(true|false)\b`, or only a set of characters, like `[{}()]`, are looked up in a faster way, so *keep them in exactly that form*.

If the language has a short name, add it to `normalizeLang()`. Finally, add the language to `TestCodeAsLipglossDrawsIt`.

## Testing

The tests are in `view/highlight_test.go` and `view/diffview/diffview_test.go`. They cover every language and its other names, unknown languages, emails with several blocks, and the whole way from the email to the screen. The tests for the sanitizer are in `internal/htmlsanitizer`.

```bash
go test ./view/... -run 'TestHighlight|TestRenderCodeBlock|TestCode|TestProcessBody.*Code|TestNormalizeLang' -v
```
