// In the product page, in addition to page.js: what film.go asks it. With ?level the page hands its film to window.stage, before it has drawn anything.
const film = {
  place: null, // in the film, where its last frame was
  stage: null,
  reason: '', // why there is no film
  texts: true, // whether the headlines that belong to the film are drawn
  /** 'film' once it is there, 'flat' if pictures stand for it, else '' */
  ready() {
    const c = document.documentElement.classList
    return c.contains('flat') ? 'flat' : c.contains('film') && document.fonts.check('600 40px "Atkinson Next"') ? 'film' : ''
  },
  frames: async n => { while (n--) await new Promise(r => requestAnimationFrame(r)) },
  /** Takes all texts away. They keep their place: the film leaves room for them. */
  bare() {
    const style = document.createElement('style')
    style.textContent = 'body > :not(#film), body > :not(#film) * { visibility: hidden !important }'
    document.head.append(style)
  },
  /** To the step with this id, or to the end of the page */
  go(id) {
    const e = document.getElementById(id)
    scrollTo({ top: e.matches('.end') ? document.documentElement.scrollHeight : e.offsetTop, behavior: 'instant' })
  },
  /** Whether the still of this chapter is drawn. The page changes to it a moment after the scrolling. */
  async drawn(id) {
    const { STEPS, END, placeAt } = await import('/js/film.js'), step = film.steps().findIndex(e => e.id === id)
    await film.frames(2)
    const canvas = document.querySelector('#film')
    return !canvas.matches('.change') && getComputedStyle(canvas).opacity === '1' && (step < 0 ? film.place > END : film.place === placeAt(STEPS[step]))
  },
  steps: () => [...document.querySelectorAll('main > .chapter')],
  /** Where the page is: the step, counted from 1, and one more for the page below the film; and whether the scrolling and the film have come to rest there. */
  async at() {
    const { STEPS, placeAt } = await import('/js/film.js')
    await film.frames(2) // the page looks once in each
    const steps = film.steps(), below = document.querySelector('.rest')
    const words = e => e?.innerText.replace(/\s+/g, ' ').trim() ?? ''
    if (scrollY >= below.offsetTop - 2) return { step: steps.length + 1, name: 'below', headline: words(below.querySelector('h2')), rest: Math.abs(scrollY - below.offsetTop) < 2 }
    const i = [...document.querySelectorAll('#steps button')].findIndex(b => b.getAttribute('aria-current') === 'step')
    const on = [...document.querySelectorAll('.beat.on')] // the text one sees
    return {
      step: i + 1, name: steps[i]?.id ?? '', headline: on.map(b => words(b.querySelector('h1, h2'))).join(' + '),
      rest: i >= 0 && Math.abs(scrollY - steps[i].offsetTop) < 2 && Math.abs(film.place - placeAt(STEPS[i])) < 1e-6 && on.length === 1 && steps[i].contains(on[0]),
    }
  },
}
Object.defineProperty(window, 'stage', {
  get: () => film.stage,
  set(stage) {
    film.stage = stage
    const frame = stage.film.frame
    stage.film.frame = function (at, ...more) { film.place = at; return frame.call(this, at, ...more) }
    if (!film.texts) stage.world.title = () => {}
  },
})
{
  const info = console.info
  console.info = (...words) => { film.reason = words.join(' '); info.apply(console, words) }
}
