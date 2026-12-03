import { describe, expect, it, vi } from 'vitest'
import { Pencil, Plus, Trash2 } from '@lucide/vue'
import { mountPage, openMenu, settle } from '@/test/mount'
import type { PageAction } from './pageActions'
import PageHeader from './PageHeader.vue'

function actions(overrides: Partial<Record<string, Partial<PageAction>>> = {}): PageAction[] {
  const base: PageAction[] = [
    { key: 'create', label: 'New thing', icon: Plus, kind: 'primary', onSelect: vi.fn() },
    { key: 'edit', label: 'Edit', icon: Pencil, onSelect: vi.fn() },
    { key: 'rename', label: 'Rename', kind: 'menu', onSelect: vi.fn() },
    { key: 'delete', label: 'Delete', icon: Trash2, kind: 'destructive', onSelect: vi.fn() },
  ]
  return base.map((a) => ({ ...a, ...overrides[a.key] }))
}

async function render(props: Record<string, unknown>) {
  const { wrapper, router } = await mountPage(PageHeader, { props })
  return { wrapper, router }
}

describe('PageHeader', () => {
  it('shows the title as the page heading, with the description', async () => {
    const { wrapper } = await render({ title: 'nas-01', description: 'Machines registered for backup' })
    expect(wrapper.get('h1').text()).toBe('nas-01')
    expect(wrapper.text()).toContain('Machines registered for backup')
  })

  it('goes back to the given route', async () => {
    const { wrapper, router } = await render({ title: 'nas-01', back: '/agents', backLabel: 'Back to agents' })
    await wrapper.get('button[aria-label="Back to agents"]').trigger('click')
    expect(router.push).toHaveBeenCalledWith('/agents')
  })

  it('keeps the primary action a button, named for screen readers when its label hides on phones', async () => {
    const list = actions()
    const { wrapper } = await render({ title: 'Policies', actions: list })
    const create = wrapper.get('[data-testid="create"]')
    expect(create.attributes('aria-label')).toBe('New thing')
    expect(create.get('span').classes()).toContain('sr-only')
    await create.trigger('click')
    expect(list[0]!.onSelect).toHaveBeenCalled()
  })

  it('shows secondary actions as buttons on wide screens only and lists them in the menu for phones', async () => {
    const { wrapper } = await render({ title: 'x', actions: actions() })
    expect(wrapper.get('[data-testid="edit"]').element.parentElement!.className).toContain('hidden lg:inline-flex')
    await openMenu(wrapper, '[data-testid="page-actions-menu"]')
    expect(wrapper.get('[data-testid="edit-item"]').classes()).toContain('lg:hidden')
  })

  it('keeps menu and destructive actions in the overflow menu, destructive last and in red', async () => {
    const list = actions()
    const { wrapper } = await render({ title: 'x', actions: list })
    expect(wrapper.find('[data-testid="delete"]').exists()).toBe(false)
    await openMenu(wrapper, '[data-testid="page-actions-menu"]')
    const items = wrapper.findAll('[data-slot="dropdown-menu-item"]').map((i) => i.attributes('data-testid'))
    expect(items).toEqual(['edit-item', 'rename-item', 'delete-item'])
    const del = wrapper.get('[data-testid="delete-item"]')
    expect(del.attributes('data-variant')).toBe('destructive')
    await del.trigger('click')
    await settle()
    expect(list[3]!.onSelect).toHaveBeenCalled()
  })

  it('hides the menu button on wide screens when every action is a button there', async () => {
    const { wrapper } = await render({
      title: 'x',
      actions: actions({ rename: { hidden: true }, delete: { hidden: true } }),
    })
    expect(wrapper.get('[data-testid="page-actions-menu"]').classes()).toContain('lg:hidden')
  })

  it('has no menu without actions', async () => {
    const { wrapper } = await render({ title: 'x', actions: actions({ create: { hidden: true }, edit: { hidden: true }, rename: { hidden: true }, delete: { hidden: true } }) })
    expect(wrapper.find('[data-testid="page-actions-menu"]').exists()).toBe(false)
  })

  it('explains a disabled action', async () => {
    const { wrapper } = await render({
      title: 'x',
      actions: actions({ create: { disabled: true, disabledReason: 'Enable the policy to run it' } }),
    })
    const create = wrapper.get('[data-testid="create"]')
    expect(create.attributes('disabled')).toBeDefined()
    expect(create.element.parentElement!.getAttribute('title')).toBe('Enable the policy to run it')
  })
})
