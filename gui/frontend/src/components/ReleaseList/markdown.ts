// markdown: release notes from Markdown to HTML, for the subset the notes
// use: headings, paragraphs, "-" lists nested by indentation, fenced code,
// `code`, **bold**, *emphasis* and [links](https://…). The whole text is
// escaped first, so no HTML in the notes reaches the page; a link becomes
// <a data-link> for the caller to open outside the app.
import { escapeHtml } from '../../core'

const CODE_MARK = '\u0000' // stands in for a code span while the rest is formatted

// inlineHtml formats one escaped line.
function inlineHtml(text: string): string {
  const codeSpans: string[] = []
  const html = text
    .replace(/`([^`]+)`/g, (_, code: string) => `${CODE_MARK}${codeSpans.push(code) - 1}${CODE_MARK}`)
    .replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="#" data-link="$2">$1</a>')
    .replace(/\*\*([^*]+)\*\*/g, '<b>$1</b>')
    .replace(/(^|[\s(])\*([^*\s](?:[^*]*[^*\s])?)\*(?=[\s).,;:!?]|$)/g, '$1<i>$2</i>')
  return html.replace(new RegExp(`${CODE_MARK}(\\d+)${CODE_MARK}`, 'g'), (_, index: string) => `<code>${codeSpans[Number(index)]}</code>`)
}

export function markdownToHtml(markdown: string): string {
  const lines = escapeHtml(markdown.replace(/\r\n?/g, '\n').replaceAll(CODE_MARK, '')).split('\n')
  const html: string[] = []
  const listIndents: number[] = [] // the indent of each open list, outermost first
  let paragraph: string[] = []
  const closeParagraph = () => {
    if (paragraph.length) html.push(`<p>${inlineHtml(paragraph.join(' '))}</p>`)
    paragraph = []
  }
  // closeLists closes the lists indented deeper than indent (all of them by default)
  const closeLists = (indent = -1) => {
    while (listIndents.length && listIndents[listIndents.length - 1] > indent) {
      html.push('</li></ul>')
      listIndents.pop()
    }
  }
  for (let index = 0; index < lines.length; index++) {
    const line = lines[index]
    if (line.trimStart().startsWith('```')) {
      closeParagraph()
      closeLists()
      const code: string[] = []
      while (++index < lines.length && !lines[index].trimStart().startsWith('```')) code.push(lines[index])
      html.push(`<pre><code>${code.join('\n')}</code></pre>`)
      continue
    }
    const heading = /^(#{1,6})\s+(.*)$/.exec(line)
    const item = /^(\s*)[-*+]\s+(.*)$/.exec(line)
    if (heading) {
      closeParagraph()
      closeLists()
      const level = Math.min(heading[1].length + 2, 6) // the dialog's own title is the h2
      html.push(`<h${level}>${inlineHtml(heading[2])}</h${level}>`)
    } else if (item) {
      closeParagraph()
      const indent = item[1].length
      closeLists(indent)
      if (listIndents.length && listIndents[listIndents.length - 1] === indent) html.push('</li><li>')
      else {
        html.push('<ul><li>')
        listIndents.push(indent)
      }
      html.push(inlineHtml(item[2]))
    } else if (!line.trim()) {
      closeParagraph()
    } else if (listIndents.length && /^\s/.test(line)) {
      html.push(' ' + inlineHtml(line.trim())) // a list item's next line
    } else {
      closeLists()
      paragraph.push(line.trim())
    }
  }
  closeParagraph()
  closeLists()
  return html.join('')
}
