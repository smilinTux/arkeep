/** One section of a sectioned sheet form, as its jump bar lists it. */
export interface FormSectionLink {
    id: string
    label: string
    /** The section holds a field that failed validation. */
    invalid?: boolean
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

/** fieldRoot returns the top-level name of a field path: "hook_pre" for "hook_pre.timeout_secs". */
export function fieldRoot(field: string): string {
    return field.split(/[.[]/, 1)[0] ?? field
}
