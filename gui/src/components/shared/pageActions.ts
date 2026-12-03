import type { Component } from 'vue'

/** An action of a page, placed by PageHeader according to the screen width. */
export interface PageAction {
    /** Stable key; also the data-testid of the button and of the menu item. */
    key: string
    label: string
    icon?: Component
    onSelect: () => void
    /**
     * primary: the page's main action, always a button (one per page).
     * secondary (default): a button on wide screens, in the menu on phones.
     * menu: always in the overflow menu.
     * destructive: always in the overflow menu, after a separator, in red.
     */
    kind?: 'primary' | 'secondary' | 'menu' | 'destructive'
    /** Leave the action out (for example: not an admin). */
    hidden?: boolean
    disabled?: boolean
    /** A longer explanation, shown as the tooltip of the button. */
    hint?: string
    /** Why the action is disabled, shown as its tooltip and in the menu. */
    disabledReason?: string
    /** Show a spinner instead of the icon and disable the action. */
    busy?: boolean
}
