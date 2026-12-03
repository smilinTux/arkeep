/** The tabs of the destination detail page, in display order. */
export const DESTINATION_TABS = ['overview', 'snapshots', 'retention', 'integrity', 'settings', 'activity'] as const

export type DestinationTab = (typeof DESTINATION_TABS)[number]
