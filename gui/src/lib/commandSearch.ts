/**
 * Ranking for the command palette. Every word the user types must match the
 * item's label or one of its keywords (an agent's hostname, a policy's agent,
 * a destination's type), so "db pg" finds "Postgres dumps" on db-01. Better
 * matches rank first: the whole label, then a prefix, then the start of a
 * word, then anywhere inside, then letters in order ("pgdmp").
 */

export interface Searchable {
    label: string
    /** Other text the item can be found by; weighs a little less than the label. */
    keywords?: readonly string[]
}

const EXACT = 100
const PREFIX = 80
const WORD_START = 60
const INSIDE = 40
const SCATTERED = 20
const KEYWORD_WEIGHT = 0.8

/** Lower case without accents, so "Café" is found by "cafe". */
export function normalize(text: string): string {
    return text.normalize('NFKD').replace(/[̀-ͯ]/g, '').toLocaleLowerCase()
}

function isWordStart(text: string, index: number): boolean {
    if (index === 0) return true
    return !/[\p{L}\p{N}]/u.test(text[index - 1]!)
}

/**
 * How well token matches text (both already normalized): 0 for no match,
 * up to EXACT for the whole text.
 */
export function matchScore(text: string, token: string): number {
    if (token === '' || text === '') return 0
    if (text === token) return EXACT
    const first = text.indexOf(token)
    if (first === 0) return PREFIX
    if (first > 0) {
        for (let i = first; i !== -1; i = text.indexOf(token, i + 1)) {
            if (isWordStart(text, i)) return WORD_START
        }
        return INSIDE
    }
    // Letters in order with gaps: only for two letters or more, and worth less
    // the more spread out they are.
    if (token.length < 2) return 0
    let at = -1
    let start = -1
    for (const ch of token) {
        at = text.indexOf(ch, at + 1)
        if (at === -1) return 0
        if (start === -1) start = at
    }
    const span = at - start + 1
    return Math.max(1, Math.round(SCATTERED * (token.length / span)))
}

/** The score of an item for a query; 0 when some word of the query does not match. */
export function scoreItem(item: Searchable, query: string): number {
    const tokens = normalize(query).split(/\s+/).filter(Boolean)
    if (tokens.length === 0) return 1
    const label = normalize(item.label)
    const keywords = (item.keywords ?? []).filter(Boolean).map(normalize)
    let total = 0
    for (const token of tokens) {
        let best = matchScore(label, token)
        for (const keyword of keywords) {
            best = Math.max(best, matchScore(keyword, token) * KEYWORD_WEIGHT)
        }
        if (best === 0) return 0
        total += best
    }
    // The whole query inside the label beats the same words scattered.
    const whole = normalize(query).trim()
    if (tokens.length > 1 && label.includes(whole)) total += INSIDE
    return total / tokens.length
}

/**
 * The items matching query, best first; ties keep their original order. An
 * empty query keeps every item in order.
 */
export function rankItems<T extends Searchable>(items: readonly T[], query: string, limit = Infinity): T[] {
    if (query.trim() === '') return items.slice(0, limit)
    return items
        .map((item, index) => ({ item, index, score: scoreItem(item, query) }))
        .filter((r) => r.score > 0)
        .sort((a, b) => b.score - a.score || a.index - b.index)
        .slice(0, limit)
        .map((r) => r.item)
}

export interface SearchGroup<T> {
    id: string
    items: readonly T[]
    /** At most this many items are shown for the group. */
    limit?: number
}

/**
 * Ranks the items of each group and orders the groups by their best match,
 * so typing an agent's name puts Agents first and a page's name puts Pages
 * first. Groups without a match are left out. An empty query keeps the
 * groups and their items in order.
 */
export function rankGroups<T extends Searchable>(groups: readonly SearchGroup<T>[], query: string): { id: string; items: T[] }[] {
    if (query.trim() === '') {
        return groups
            .map((g) => ({ id: g.id, items: g.items.slice(0, g.limit ?? Infinity) }))
            .filter((g) => g.items.length > 0)
    }
    return groups
        .map((g, index) => {
            const ranked = rankItems(g.items, query, g.limit)
            const best = ranked.length > 0 ? scoreItem(ranked[0]!, query) : 0
            return { id: g.id, items: ranked, best, index }
        })
        .filter((g) => g.items.length > 0)
        .sort((a, b) => b.best - a.best || a.index - b.index)
        .map(({ id, items }) => ({ id, items }))
}
