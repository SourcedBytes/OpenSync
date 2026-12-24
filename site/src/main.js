import '@fontsource-variable/plus-jakarta-sans'
import '@fontsource-variable/geist-mono'

// Release assets come from the repository's latest release.
const REPO = 'https://github.com/SourcedBytes/OpenSync'
const asset = name => `${REPO}/releases/latest/download/${name}`

// The visitor's OS and CPU, best effort: Windows x64, macOS or Linux x64.
function detectAsset() {
  const ua = navigator.userAgent
  const platform = navigator.userAgentData?.platform || navigator.platform || ''
  const arm = /arm|aarch64/i.test(ua) || /arm/i.test(platform)
  if (/Win/i.test(platform) || /Windows/i.test(ua)) return arm ? 'openroute-desktop-windows-arm64.exe' : 'openroute-desktop-windows-amd64.exe'
  if (/Mac/i.test(platform) || /Mac OS X/i.test(ua)) return 'openroute-desktop-darwin-universal.zip'
  if (/Linux/i.test(platform) && !/Android/i.test(ua)) return arm ? 'openroute-desktop-linux-arm64.tar.gz' : 'openroute-desktop-linux-amd64.tar.gz'
  return ''
}

const labels = {
  'openroute-desktop-windows-amd64.exe': 'Download for Windows',
  'openroute-desktop-windows-arm64.exe': 'Download for Windows ARM',
  'openroute-desktop-darwin-universal.zip': 'Download for macOS',
  'openroute-desktop-linux-amd64.tar.gz': 'Download for Linux',
  'openroute-desktop-linux-arm64.tar.gz': 'Download for Linux ARM',
}

for (const link of document.querySelectorAll('[data-asset]')) link.href = asset(link.dataset.asset)

const mine = detectAsset()
if (mine) {
  const hero = document.getElementById('hero-download')
  hero.href = asset(mine)
  hero.textContent = labels[mine]
  document.querySelector(`[data-asset="${mine}"]`)?.classList.add('mine')
}

// Install tabs, with arrow-key movement between them.
const tabs = [...document.querySelectorAll('[role="tab"]')]
function select(tab) {
  for (const t of tabs) {
    const on = t === tab
    t.setAttribute('aria-selected', String(on))
    t.tabIndex = on ? 0 : -1
    document.getElementById(t.getAttribute('aria-controls')).hidden = !on
  }
}
tabs.forEach((tab, i) => {
  tab.addEventListener('click', () => select(tab))
  tab.addEventListener('keydown', event => {
    const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0
    if (!step) return
    const next = tabs[(i + step + tabs.length) % tabs.length]
    select(next)
    next.focus()
  })
})
if (/Win/i.test(navigator.platform || '')) select(document.getElementById('tab-win'))

// Copy buttons.
for (const button of document.querySelectorAll('.copy')) {
  button.addEventListener('click', async () => {
    const text = button.parentElement.querySelector('code').textContent
    try {
      await navigator.clipboard.writeText(text)
      button.textContent = 'Copied'
    } catch {
      button.textContent = 'Select and copy'
    }
    setTimeout(() => { button.textContent = 'Copy' }, 1600)
  })
}

// Fade sections in as they enter the viewport.
const sections = document.querySelectorAll('.feature .wrap, .get .wrap')
if ('IntersectionObserver' in window) {
  const seen = new IntersectionObserver(entries => {
    for (const e of entries) if (e.isIntersecting) { e.target.classList.add('in'); seen.unobserve(e.target) }
  }, { rootMargin: '0px 0px -10% 0px' })
  for (const s of sections) { s.classList.add('reveal'); seen.observe(s) }
}
