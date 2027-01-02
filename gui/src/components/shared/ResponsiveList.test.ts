import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { mountPage, settle } from '@/test/mount'
import type { ListSort } from '@/composables/useListSort'
import { useSelection } from '@/composables/useSelection'
import type { ListColumn } from './listColumns'
import ResponsiveList from './ResponsiveList.vue'

interface Row { id: string; name: string; status: string; agent: string; os: string }

const rows: Row[] = [
  { id: '1', name: 'Web server files', status: 'Failed', agent: 'web-01', os: 'linux' },
  { id: '2', name: 'Photo library', status: 'Running', agent: 'nas-01', os: 'linux' },
]

const columns: ListColumn[] = [
  { key: 'name', label: 'Name', mobile: 'title', sort: 'name' },
  { key: 'agent', label: 'Agent', mobileLabel: true, sort: 'agent', sortFirst: 'desc' },
  { key: 'os', label: 'OS', mobile: 'hidden', from: 'xl' },
  { key: 'status', label: 'Status', mobile: 'status' },
]

// On a phone, the list asks for the (max-width: 47.99rem) media query.
function onPhone() {
  vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
    matches: query.includes('max-width'),
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }))
}

function fakeSort(): ListSort {
  return {
    sortKey: ref('name'),
    sortOrder: ref('asc'),
    queryParams: ref(''),
    toggle: vi.fn(),
    set: vi.fn(),
  } as unknown as ListSort
}

async function render(props: Record<string, unknown> = {}, slots: Record<string, unknown> = {}) {
  const Host = defineComponent({
    setup: () => () => h(ResponsiveList as never, { items: rows, columns, label: 'Jobs', ...props }, {
      status: ({ item }: { item: Row }) => h('span', { 'data-testid': 'status' }, item.status),
      ...slots,
    }),
  })
  return mountPage(Host)
}

describe('ResponsiveList', () => {
  afterEach(() => vi.restoreAllMocks())

  describe('wide', () => {
    it('draws a table, with a slot or the field for each cell', async () => {
      const { wrapper } = await render()
      expect(wrapper.find('[data-testid="list-table"]').exists()).toBe(true)
      expect(wrapper.findAll('th').map((th) => th.text())).toEqual(['Name', 'Agent', 'OS', 'Status'])
      const cells = wrapper.findAll('tbody tr')[0]!.findAll('td').map((td) => td.text())
      expect(cells).toEqual(['Web server files', 'web-01', 'linux', 'Failed'])
    })

    it('hides lower priority columns when the list is narrow', async () => {
      const { wrapper } = await render()
      // Container queries: the list's own width decides, not the window's.
      expect(wrapper.get('[data-testid="list-table"]').element.parentElement!.classList).toContain('@container')
      expect(wrapper.findAll('th')[2]!.classes()).toEqual(expect.arrayContaining(['hidden', '@4xl:table-cell']))
      expect(wrapper.findAll('tbody tr')[0]!.findAll('td')[2]!.classes()).toContain('@4xl:table-cell')
    })

    it('opens a row by click and by Enter, but not from its actions', async () => {
      const { wrapper, router } = await render(
        { to: (r: Row) => `/jobs/${r.id}`, rowLabel: (r: Row) => `View ${r.name}` },
        { actions: () => h('button', { 'data-testid': 'menu' }, 'more') },
      )
      const row = wrapper.findAll('tbody tr')[1]!
      expect(row.attributes('role')).toBe('link')
      expect(row.attributes('aria-label')).toBe('View Photo library')
      await row.trigger('click')
      expect(router.push).toHaveBeenCalledWith('/jobs/2')
      await row.trigger('keyup', { key: 'Enter' })
      expect(router.push).toHaveBeenCalledTimes(2)
      await row.get('[data-testid="menu"]').trigger('click')
      expect(router.push).toHaveBeenCalledTimes(2)
    })

    it('sorts from the column headers', async () => {
      const sort = fakeSort()
      const { wrapper } = await render({ sort })
      expect(wrapper.findAll('th')[0]!.attributes('aria-sort')).toBe('ascending')
      await wrapper.findAll('th')[1]!.get('button').trigger('click')
      expect(sort.toggle).toHaveBeenCalledWith('agent', 'desc')
    })

    it('shows the empty slot across the table', async () => {
      const { wrapper } = await render({ items: [] }, { empty: () => h('p', 'No jobs yet') })
      expect(wrapper.get('td[colspan="4"]').text()).toBe('No jobs yet')
    })

    it('expands a row that shows a detail', async () => {
      const open = ref<string | null>(null)
      const { wrapper } = await render(
        { select: (r: Row) => { open.value = r.id }, expanded: (r: Row) => open.value === r.id },
        { detail: ({ item }: { item: Row }) => h('pre', `details of ${item.name}`) },
      )
      const row = wrapper.findAll('tbody tr')[0]!
      expect(row.attributes('aria-expanded')).toBe('false')
      await row.trigger('click')
      await settle()
      expect(wrapper.get('pre').text()).toBe('details of Web server files')
      // Cells do not wrap by default: a long error here would push the other columns out of view.
      expect(wrapper.get('td:has(pre)').classes()).toContain('whitespace-normal')
    })
  })

  describe('narrow (on a phone until the list is measured)', () => {
    it('draws cards: the title links to the row, status and actions on top, the rest in one line', async () => {
      onPhone()
      const { wrapper } = await render(
        { to: (r: Row) => `/jobs/${r.id}`, rowLabel: (r: Row) => `View ${r.name}` },
        { actions: () => h('button', { 'data-testid': 'menu' }, 'more') },
      )
      expect(wrapper.find('table').exists()).toBe(false)
      const cards = wrapper.findAll('[data-testid="list-card"]')
      expect(cards).toHaveLength(2)
      const link = cards[0]!.get('a')
      expect(link.attributes('href')).toBe('/jobs/1')
      expect(link.attributes('aria-label')).toBe('View Web server files')
      expect(link.text()).toBe('Web server files')
      expect(cards[0]!.get('[data-testid="status"]').text()).toBe('Failed')
      expect(cards[0]!.find('[data-testid="menu"]').exists()).toBe(true)
      // The agent is labelled; the OS column stays off the card.
      expect(cards[0]!.get('[data-column="agent"]').text()).toBe('Agent web-01')
      expect(cards[0]!.find('[data-column="os"]').exists()).toBe(false)
      expect(cards[0]!.text()).not.toContain('linux')
    })

    it('leaves a cell empty when its slot draws nothing, without the raw field', async () => {
      onPhone()
      const { wrapper } = await render({}, { agent: () => [] })
      expect(wrapper.get('[data-column="agent"]').text()).toBe('Agent')
      expect(wrapper.text()).not.toContain('web-01')
    })

    it('offers the sortable columns in a Sort by select', async () => {
      onPhone()
      const sort = fakeSort()
      const { wrapper } = await render({ sort })
      const select = wrapper.get('select[data-testid="list-sort"]')
      expect(select.findAll('option').map((o) => o.text())).toEqual([
        'Name, ascending', 'Name, descending', 'Agent, ascending', 'Agent, descending',
      ])
      expect((select.element as HTMLSelectElement).value).toBe('name:asc')
      await select.setValue('agent:desc')
      expect(sort.set).toHaveBeenCalledWith('agent', 'desc')
    })

    it('shows skeleton cards while loading and the empty slot without rows', async () => {
      onPhone()
      const loading = await render({ loading: true })
      expect(loading.wrapper.get('ul').attributes('aria-busy')).toBe('true')
      const empty = await render({ items: [] }, { empty: () => h('p', 'No jobs yet') })
      expect(empty.wrapper.text()).toContain('No jobs yet')
      expect(empty.wrapper.find('[data-testid="list-card"]').exists()).toBe(false)
    })
  })

  describe('selection', () => {
    it.each([['a table', () => {}], ['cards', onPhone]])('checks rows in %s without opening them', async (_, layout) => {
      layout()
      const selection = useSelection(ref(rows), (r) => r.status === 'Running')
      const { wrapper, router } = await render({ selection, selectName: (r: Row) => r.name, to: (r: Row) => `/jobs/${r.id}` })
      const path = router.currentRoute.value.path

      // Only a row an action applies to has a checkbox.
      const boxes = wrapper.findAll('[data-testid="select-row"]')
      expect(boxes.map((b) => b.attributes('aria-label'))).toEqual(['Select Photo library'])
      await boxes[0]!.trigger('click')
      await settle()
      expect(selection.selected.value.map((r) => r.id)).toEqual(['2'])
      expect(router.currentRoute.value.path).toBe(path)

      await wrapper.get('[data-testid="select-all"]').trigger('click')
      await settle()
      expect(selection.count.value).toBe(0)
    })

    it('draws no checkbox without a selection', async () => {
      const { wrapper } = await render()
      expect(wrapper.find('[data-testid="select-row"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="select-all"]').exists()).toBe(false)
    })
  })
})
