/** One section of a sectioned sheet form, as its jump bar lists it. */
export interface FormSectionLink {
    id: string
    label: string
    /** The section holds a field that failed validation. */
    invalid?: boolean
    /** The error messages of its fields, once the form was submitted. */
    messages?: string[]
}

/**
 * invalidSections returns the ids of the sections, in form order, that hold a
 * field with an error. errors is the vee-validate error bag (keys like "name"
 * or "sources[0].path"), sectionOf maps a field path to its section.
 */
export function invalidSections(
    errors: Record<string, string | undefined>,
    sectionOf: (field: string) => string | undefined,
    order: readonly string[],
): string[] {
    const hit = new Set<string>()
    for (const [field, message] of Object.entries(errors)) {
        if (!message) continue
        const section = sectionOf(field)
        if (section) hit.add(section)
    }
    return order.filter((id) => hit.has(id))
}

/**
 * sectionMessages returns the distinct error messages of each section, keyed
 * by section id, in the order of the error bag. The messages of fields
 * outside any section are under the key "". The error summary lists them, so
 * that an error is never silent: a field can fail validation while it is not
 * shown (a folded option, a field of another type).
 */
export function sectionMessages(
    errors: Record<string, string | undefined>,
    sectionOf: (field: string) => string | undefined,
): Map<string, string[]> {
    const out = new Map<string, string[]>()
    for (const [field, message] of Object.entries(errors)) {
        if (!message) continue
        const key = sectionOf(field) ?? ''
        const list = out.get(key) ?? []
        if (!list.includes(message)) list.push(message)
        out.set(key, list)
    }
    return out
}

/** fieldRoot returns the top-level name of a field path: "hook_pre" for "hook_pre.timeout_secs". */
export function fieldRoot(field: string): string {
    return field.split(/[.[]/, 1)[0] ?? field
}
