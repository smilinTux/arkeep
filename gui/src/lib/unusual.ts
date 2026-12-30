import { i18n } from '@/i18n'
import { formatBytes, formatCount } from '@/lib/format'
import type { UnusualFinding } from '@/types'

/**
 * What makes a snapshot unusual, one short phrase per reason: "Files: 0,
 * usually about 4,800". A reason this GUI does not know is left out.
 */
export function unusualReasons(f: UnusualFinding): string[] {
    const { t } = i18n.global
    return f.reasons.flatMap((reason) => {
        switch (reason) {
            case 'files_missing':
                return [t('unusual.filesMissing', { n: formatCount(f.files), usual: formatCount(f.usual_files) })]
            case 'size_dropped':
                return [t('unusual.sizeDropped', { size: formatBytes(f.bytes), usual: formatBytes(f.usual_bytes) })]
            case 'mostly_new_data':
                return [t('unusual.mostlyNewData', { n: f.new_data_percent, usual: f.usual_new_data_percent })]
            default:
                return []
        }
    })
}
