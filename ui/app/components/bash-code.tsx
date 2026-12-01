import type { ReactNode } from "react"

// Minimal Bash highlighting for the copyable commands the dashboard renders:
// commands, flags, quoted strings, operators, variables, and heredoc bodies
// (shown as YAML keys and values). It never alters the copied text.
const SHELL = /(#.*$)|('[^']*'?)|("(?:\\.|[^"\\])*"?)|(<<-?'?[A-Za-z_]+'?)|(&&|\|\||[|;>])|(\$\{?[A-Za-z_][A-Za-z0-9_]*\}?)|(--?[A-Za-z][\w-]*)|(\s+)|([^\s'"|;&>$#]+)|([\s\S])/g

function shellLine(line: string, key: string): ReactNode[] {
  const out: ReactNode[] = []
  let commandNext = true
  let i = 0
  for (const match of line.matchAll(SHELL)) {
    const [text, comment, single, double, heredoc, operator, variable, flag, space, word] = match
    const k = `${key}-${i++}`
    if (space) { out.push(text); continue }
    if (comment) out.push(<span key={k} className="italic text-muted-foreground">{text}</span>)
    else if (single || double) out.push(<span key={k} className="text-emerald-700">{text}</span>)
    else if (heredoc) out.push(<span key={k} className="text-purple-700">{text}</span>)
    else if (operator) { out.push(<span key={k} className="text-muted-foreground">{text}</span>); commandNext = true; continue }
    else if (variable) out.push(<span key={k} className="text-amber-700">{text}</span>)
    else if (flag) out.push(<span key={k} className="text-sky-700">{text}</span>)
    else if (commandNext && word) out.push(<span key={k} className="font-semibold text-brand-text">{text}</span>)
    else out.push(text)
    commandNext = false
  }
  return out
}

function yamlLine(line: string, key: string): ReactNode {
  const match = /^(\s*(?:- )?)([\w./-]+)(:)(.*)$/.exec(line)
  if (!match) return <span key={key}>{line}</span>
  const [, indent, name, colon, rest] = match
  return <span key={key}>{indent}<span className="text-sky-700">{name}</span><span className="text-muted-foreground">{colon}</span><span className="text-emerald-700">{rest}</span></span>
}

function highlight(value: string): ReactNode[] {
  const out: ReactNode[] = []
  const lines = value.split("\n")
  let delimiter: string | null = null
  lines.forEach((line, n) => {
    const key = `l${n}`
    let rendered: ReactNode
    if (delimiter !== null) {
      rendered = line.trim() === delimiter ? <span className="text-purple-700">{line}</span> : yamlLine(line, key)
      if (line.trim() === delimiter) delimiter = null
    } else {
      rendered = shellLine(line, key)
      delimiter = /<<-?'?([A-Za-z_]+)'?/.exec(line)?.[1] ?? null
    }
    out.push(<span key={key}>{rendered}{n < lines.length - 1 ? "\n" : ""}</span>)
  })
  return out
}

export default function BashCode({ value }: { value: string }) {
  return <>{highlight(value)}</>
}
