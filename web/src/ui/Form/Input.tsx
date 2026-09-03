import type { InputHTMLAttributes, SelectHTMLAttributes, TextareaHTMLAttributes } from 'react'
import './Form.css'

type Extra = { mono?: boolean; invalid?: boolean }

function cls(base: string, { mono, invalid }: Extra, className?: string) {
  return [base, mono ? 'is-mono' : '', invalid ? 'is-invalid' : '', className ?? ''].filter(Boolean).join(' ')
}

export function Input({ mono, invalid, className, ...rest }: InputHTMLAttributes<HTMLInputElement> & Extra) {
  return <input className={cls('input', { mono, invalid }, className)} {...rest} />
}

export function Select({ mono, invalid, className, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement> & Extra) {
  return (
    <select className={cls('select', { mono, invalid }, className)} {...rest}>
      {children}
    </select>
  )
}

export function Textarea({ mono, invalid, className, ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement> & Extra) {
  return <textarea className={cls('textarea', { mono, invalid }, className)} {...rest} />
}
