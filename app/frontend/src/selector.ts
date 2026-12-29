// Keep the select as the form control so dynamic options, labels and existing
// change handlers work in both the workspace and modal dialogs.
export function installSelectors() {
  let active: HTMLSelectElement | undefined
  const menu = document.createElement('div')
  menu.className = 'cera-options'
  menu.id = 'cera-options'
  menu.setAttribute('role', 'listbox')
  let cursor = -1
  let query = ''
  let typedAt = 0
  const observer = new MutationObserver(() => close())

  function close() {
    if (!active) return
    observer.disconnect()
    for (const attr of ['aria-controls', 'aria-expanded', 'aria-activedescendant']) active.removeAttribute(attr)
    menu.remove()
    active = undefined
    query = ''
  }

  function highlight(index: number, scroll = true) {
    const row = menu.children[index]
    if (!row || row.hasAttribute('aria-disabled')) return
    menu.children[cursor]?.classList.remove('current')
    cursor = index
    row.classList.add('current')
    active?.setAttribute('aria-activedescendant', row.id)
    if (scroll) row.scrollIntoView({ block: 'nearest' })
  }

  function choose(index: number) {
    const select = active
    if (!select || select.matches(':disabled') || !select.options[index] || select.options[index].disabled) return
    close()
    if (select.selectedIndex === index) return
    select.selectedIndex = index
    for (const name of ['input', 'change']) select.dispatchEvent(new Event(name, { bubbles: true }))
  }

  function open(select: HTMLSelectElement) {
    close()
    if (!select.options.length || select.matches(':disabled')) return
    select.focus({ preventScroll: true })
    active = select
    const options = Array.from(select.options)
    menu.replaceChildren(...options.map((option, i) => {
      const row = document.createElement('div')
      row.id = 'cera-option-' + i
      row.setAttribute('role', 'option')
      row.setAttribute('aria-selected', String(option.selected))
      if (option.disabled) row.setAttribute('aria-disabled', 'true')
      row.textContent = option.label
      row.title = option.label
      row.onmousemove = () => highlight(i, false)
      row.onclick = () => choose(i)
      return row
    }))
    const rect = select.getBoundingClientRect()
    const below = window.innerHeight - rect.bottom - 12
    const above = rect.top - 12
    const up = below < Math.min(options.length * 32 + 10, 280) && above > below
    menu.style.minWidth = Math.min(window.innerWidth - 16, Math.max(124, rect.width)) + 'px'
    menu.style.maxHeight = Math.max(32, Math.min(280, up ? above : below)) + 'px'
    menu.style.top = up ? 'auto' : rect.bottom + 4 + 'px'
    menu.style.bottom = up ? window.innerHeight - rect.top + 4 + 'px' : 'auto'
    menu.style.left = '0px'
    const host = select.closest('dialog') ?? document.body
    host.append(menu)
    menu.style.left = Math.max(8, Math.min(rect.left, window.innerWidth - menu.offsetWidth - 8)) + 'px'
    select.setAttribute('aria-controls', menu.id)
    select.setAttribute('aria-expanded', 'true')
    cursor = -1
    highlight(select.selectedIndex < 0 ? options.findIndex(o => !o.disabled) : select.selectedIndex)
    observer.observe(select, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ['disabled', 'hidden'] })
  }

  const single = (target: EventTarget | null) => {
    const el = target as HTMLSelectElement | null
    return el?.tagName === 'SELECT' && !el.multiple && el.size <= 1 ? el : undefined
  }
  document.addEventListener('mousedown', e => {
    if (menu.contains(e.target as Node)) { e.preventDefault(); return }
    const select = single(e.target)
    if (select !== active) close()
    if (select && e.button === 0) e.preventDefault()
  }, true)
  document.addEventListener('click', e => {
    const select = single(e.target)
    if (!select) return
    e.preventDefault()
    if (active === select) close()
    else open(select)
  }, true)
  document.addEventListener('keydown', e => {
    const select = single(e.target)
    if (!select || e.ctrlKey || e.metaKey || e.isComposing) return
    if (e.key === 'Tab') { close(); return }
    const toggle = [' ', 'Enter', 'F4'].includes(e.key)
    const nav = ['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)
    if (!active && !toggle && !nav) return
    if (!toggle && !nav && e.key !== 'Escape' && e.key.length !== 1) return
    e.preventDefault()
    e.stopPropagation()
    if (e.key === 'Escape' || (active && e.key === 'F4')) return close()
    if (!active) return open(select)
    if (toggle) return choose(cursor)
    const items = Array.from(select.options)
    if (!nav) {
      query = (Date.now() - typedAt > 700 ? '' : query) + e.key.toLowerCase()
      typedAt = Date.now()
      return highlight(items.findIndex(o => !o.disabled && o.label.toLowerCase().startsWith(query)))
    }
    const step = e.key === 'ArrowUp' || e.key === 'End' ? -1 : 1
    let i = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : cursor + step
    while (items[i]?.disabled) i += step
    highlight(i)
  }, true)
  document.addEventListener('focusout', e => { if (active === e.target) close() })
  document.addEventListener('scroll', e => { if (e.target !== menu) close() }, true)
  window.addEventListener('resize', close)
  window.addEventListener('blur', close)
}
