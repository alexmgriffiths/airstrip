import type { ButtonHTMLAttributes, ReactNode } from 'react'
import { Link } from 'react-router-dom'
import './Button.css'

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger'
export type ButtonSize = 'sm' | 'md' | 'lg'

type Base = {
  variant?: ButtonVariant
  size?: ButtonSize
  /** Stretch to the container width. */
  block?: boolean
  /** Shows a spinner and disables the control. */
  loading?: boolean
  className?: string
  children: ReactNode
}

type AsButton = Base &
  Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'className' | 'children'> & { to?: undefined; href?: undefined }
type AsRouterLink = Base & { to: string; href?: undefined; disabled?: boolean }
type AsAnchor = Base & { href: string; to?: undefined; target?: string; rel?: string; disabled?: boolean }

export type ButtonProps = AsButton | AsRouterLink | AsAnchor

function classes({ variant = 'secondary', size = 'md', block, loading, className }: Base) {
  return [
    'btn',
    `btn--${variant}`,
    size !== 'md' ? `btn--${size}` : '',
    block ? 'btn--block' : '',
    loading ? 'is-loading' : '',
    className ?? '',
  ]
    .filter(Boolean)
    .join(' ')
}

/**
 * The one button. `primary` is the accent-coloured call to action (one per
 * view), `secondary` is the default outlined button, `ghost` has no frame,
 * `danger` is for destructive actions. Renders a router Link with `to`, an
 * anchor with `href`, otherwise a real button.
 */
export function Button(props: ButtonProps) {
  const cls = classes(props)
  const inner = (
    <>
      {props.loading && <span className="btn__spinner" aria-hidden="true" />}
      <span className="btn__label">{props.children}</span>
    </>
  )
  if (props.to !== undefined) {
    const { to, disabled } = props
    return (
      <Link to={to} className={cls} aria-disabled={disabled || props.loading || undefined}>
        {inner}
      </Link>
    )
  }
  if (props.href !== undefined) {
    const { href, target, rel, disabled } = props
    return (
      <a href={href} target={target} rel={rel} className={cls} aria-disabled={disabled || props.loading || undefined}>
        {inner}
      </a>
    )
  }
  const { variant, size, block, loading, className, children, disabled, type = 'button', ...rest } = props
  void variant
  void size
  void block
  void className
  void children
  return (
    <button type={type} className={cls} disabled={disabled || loading} {...rest}>
      {inner}
    </button>
  )
}
