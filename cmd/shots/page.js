// In every page the pictures are taken of: what the steps in table.go use. A step returns true once it is done, and is tried again until then.
try { localStorage.setItem('mt-auftakt', '1') } catch { /* not a page of the program */ } // no opening film in front of the form
const shots = {
  /** The first visible element. text: exactly what it says, with „contains“ a part of it */
  find(selector, text = '', contains = false) {
    const words = e => e.textContent.replace(/\s+/g, ' ').trim()
    return [...document.querySelectorAll(selector)].find(e => e.checkVisibility({ visibilityProperty: true })
      && (!text || (contains ? words(e).includes(text) : words(e) === text)))
  },
  see: (selector, text) => !!shots.find(selector, text, true),
  open(hash) { location.hash = hash; return true },
  click(selector, text) {
    const e = shots.find(selector, text)
    if (!e || e.disabled) return false
    e.click()
    return true
  },
  fill(selector, value) {
    const e = shots.find(selector)
    if (!e || e.disabled) return false
    e.value = value
    for (const type of ['input', 'change']) e.dispatchEvent(new Event(type, { bubbles: true }))
    return e.value === value
  },
  /** Scrolls until the element is y below the upper edge of the window */
  scroll(selector, text, y) {
    const e = shots.find(selector, text)
    if (!e) return false
    window.scrollBy({ top: e.getBoundingClientRect().top - y, behavior: 'instant' })
    return Math.abs(e.getBoundingClientRect().top - y) < 1
  },
  /** Other words in a text or a field */
  replace(selector, pattern, words) {
    const e = shots.find(selector)
    if (!e) return false
    const found = new RegExp(pattern)
    if (found.test(e.value ?? '')) { e.value = e.value.replace(found, words); return true }
    const texts = document.createTreeWalker(e, NodeFilter.SHOW_TEXT)
    while (texts.nextNode()) {
      const t = texts.currentNode
      if (found.test(t.data)) { t.data = t.data.replace(found, words); return true }
    }
    return false
  },
  hide(selector) {
    const e = shots.find(selector)
    if (!e) return false
    e.style.display = 'none'
    return true
  },
  /** Waits until everything is drawn, and says what to cut out: from the upper edge of one element to the lower one of another, or the whole window */
  async ready(from, to, above, beside, below) {
    document.activeElement?.blur()
    await document.fonts.ready
    await Promise.all([...document.images].map(i => i.decode().catch(() => {})))
    for (let i = 0; i < 3; i++) await new Promise(r => requestAnimationFrame(r))
    if (!from) return { x: scrollX, y: scrollY, width: innerWidth, height: innerHeight }
    const [a, b] = [shots.find(from), shots.find(to)].map(e => e?.getBoundingClientRect())
    if (!a || !b) return null
    const pixel = v => Math.round(v * devicePixelRatio) / devicePixelRatio
    const x = pixel(Math.min(a.left, b.left) - beside)
    const y = pixel(a.top - above)
    return { x: x + scrollX, y: y + scrollY, width: pixel(Math.max(a.right, b.right) + beside) - x, height: pixel(b.bottom + below) - y }
  },
}
