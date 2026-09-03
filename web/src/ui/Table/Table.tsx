import type { ReactNode, TableHTMLAttributes } from 'react'
import './Table.css'

/** A plain data table meant to sit flush inside a Card. */
export function Table({ children, className, ...rest }: { children: ReactNode } & TableHTMLAttributes<HTMLTableElement>) {
  return (
    <div className="table-wrap">
      <table className={['table', className ?? ''].filter(Boolean).join(' ')} {...rest}>
        {children}
      </table>
    </div>
  )
}

/** Label / value pairs, for read-backs and "about" panels. */
export function KeyValue({ items }: { items: { key: string; value: ReactNode }[] }) {
  return (
    <dl className="kv">
      {items.map((it) => (
        <div className="kv__row" key={it.key}>
          <dt className="kv__key">{it.key}</dt>
          <dd className="kv__val">{it.value}</dd>
        </div>
      ))}
    </dl>
  )
}
