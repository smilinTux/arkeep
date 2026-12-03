import type { HTMLAttributes } from 'vue'
import type { SortOrder } from '@/composables/useListSort'

/**
 * One column of a ResponsiveList. The same definition draws the table cell
 * from the md breakpoint and the card on phones; the cell content comes from
 * the list's slot named after key.
 */
export interface ListColumn {
    key: string
    /** Column header; also names the column in the phone sort menu. */
    label?: string
    /** Tooltip of the column header. */
    title?: string
    /** Server sort key of this column, when the list can sort by it. */
    sort?: string
    /** Order of the first click on a column not sorted yet. */
    sortFirst?: SortOrder
    /**
     * Its place on a phone card: the title line, the status corner, one
     * item of the muted meta line (default), or not shown.
     */
    mobile?: 'title' | 'status' | 'meta' | 'hidden'
    /** Prefix the meta item with the column label ("Last run 3h ago"). */
    mobileLabel?: boolean
    /** Narrowest table width that shows the column, for lower priority columns. */
    from?: 'lg' | 'xl'
    /** Classes of the table cell (and of the card item). */
    class?: HTMLAttributes['class']
    /** Classes of the table header cell. */
    headClass?: HTMLAttributes['class']
}
