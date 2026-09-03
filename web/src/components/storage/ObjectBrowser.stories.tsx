import type { Meta, StoryObj } from '@storybook/react-vite'
import { useMemo, useState } from 'react'
import type { StorageObject } from '../../api/types'
import * as fx from '../../fixtures'
import { ObjectBrowser, type Upload } from './ObjectBrowser'

const meta = {
  title: 'Storage/ObjectBrowser',
  component: ObjectBrowser,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof ObjectBrowser>

export default meta
type Story = StoryObj<typeof meta>

/** A tiny in-memory bucket so the story behaves like the real page. */
function Demo({ start = 'uploads/', uploads: initialUploads = [], selected }: { start?: string; uploads?: Upload[]; selected?: string }) {
  const [objects, setObjects] = useState<StorageObject[]>(fx.storageObjects)
  const [prefix, setPrefix] = useState(start)
  const [selectedKey, setSelectedKey] = useState<string | null>(selected ?? null)
  const [checked, setChecked] = useState<Set<string>>(new Set())
  const [uploads, setUploads] = useState<Upload[]>(initialUploads)

  const listing = useMemo(() => {
    const prefixes = new Set<string>()
    const here: StorageObject[] = []
    for (const o of objects) {
      if (!o.key.startsWith(prefix)) continue
      const rest = o.key.slice(prefix.length)
      const slash = rest.indexOf('/')
      if (slash >= 0) prefixes.add(prefix + rest.slice(0, slash + 1))
      else here.push(o)
    }
    return { prefixes: [...prefixes].sort(), objects: here }
  }, [objects, prefix])

  const detail = selectedKey ? objects.find((o) => o.key === selectedKey) ?? null : undefined

  return (
    <ObjectBrowser
      bucket={fx.storageBucket}
      prefix={prefix}
      prefixes={listing.prefixes}
      objects={listing.objects}
      onNavigate={(p) => {
        setPrefix(p)
        setSelectedKey(null)
        setChecked(new Set())
      }}
      onRefresh={() => {}}
      selectedKey={selectedKey}
      onSelect={setSelectedKey}
      detail={detail}
      previewUrl={detail?.contentType?.startsWith('image/') ? '/fufild-mark.png' : null}
      checked={checked}
      onCheck={(k, on) =>
        setChecked((s) => {
          const n = new Set(s)
          if (on) n.add(k)
          else n.delete(k)
          return n
        })
      }
      onCheckAll={(on) => setChecked(on ? new Set(listing.objects.map((o) => o.key)) : new Set())}
      uploads={uploads}
      onUploadFiles={(files) => {
        const items: Upload[] = files.map((f, i) => ({ id: `${Date.now()}-${i}`, key: prefix + f.name, size: f.size, progress: 0, status: 'uploading' }))
        setUploads((u) => [...items, ...u])
        items.forEach((it) => {
          let p = 0
          const t = setInterval(() => {
            p = Math.min(100, p + 20)
            setUploads((u) => u.map((x) => (x.id === it.id ? { ...x, progress: p, status: p === 100 ? 'done' : 'uploading' } : x)))
            if (p === 100) {
              clearInterval(t)
              setObjects((o) => [{ key: it.key, size: it.size, lastModified: new Date().toISOString(), etag: 'new', contentType: 'application/octet-stream' }, ...o])
            }
          }, 250)
        })
      }}
      onDismissUpload={(id) => setUploads((u) => u.filter((x) => x.id !== id))}
      onDownload={() => {}}
      onDelete={async (keys) => {
        setObjects((o) => o.filter((x) => !keys.some((k) => x.key === k || (k.endsWith('/') && x.key.startsWith(k)))))
        setChecked(new Set())
        if (selectedKey && keys.includes(selectedKey)) setSelectedKey(null)
      }}
      onCreateFolder={async (name) => setObjects((o) => [...o, { key: prefix + name + '/', size: 0, lastModified: new Date().toISOString(), etag: '' }])}
      retentionDays={90}
    />
  )
}

const base = {
  bucket: '', prefix: '', prefixes: [], objects: [], onNavigate: () => {}, selectedKey: null, onSelect: () => {},
  checked: new Set<string>(), onCheck: () => {}, onCheckAll: () => {}, uploads: [], onUploadFiles: () => {},
  onDownload: () => {}, onDelete: async () => {}, onCreateFolder: async () => {},
}

export const Uploads: Story = { args: base, render: () => <Demo /> }
export const Root: Story = { args: base, render: () => <Demo start="" /> }
export const WithDetails: Story = { args: base, render: () => <Demo selected="uploads/logo-fufild.png" /> }
export const Uploading: Story = {
  args: base,
  render: () => (
    <Demo
      uploads={[
        { id: '1', key: 'uploads/q3-deck.pdf', size: 3_100_000, progress: 62, status: 'uploading' },
        { id: '2', key: 'uploads/hero.mp4', size: 41_800_000, progress: 18, status: 'uploading' },
        { id: '3', key: 'uploads/notes.md', size: 2_048, progress: 100, status: 'done' },
        { id: '4', key: 'uploads/huge.iso', size: 900_000_000, progress: 3, status: 'error', error: 'The upload link expired. Try again.' },
      ]}
    />
  ),
}
export const Empty: Story = {
  args: { ...base, bucket: fx.storageBucket, prefix: 'empty/', detail: undefined },
}
export const ErrorState: Story = {
  args: { ...base, bucket: fx.storageBucket, prefix: '', error: 'The bucket does not exist yet; it is created by the next deployment.' },
}
