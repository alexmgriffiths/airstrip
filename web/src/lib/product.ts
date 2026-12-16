import { createContext, useContext, useEffect } from 'react'
import type { Meta } from '../api/types'

/**
 * The product as the API names it. `name` is the display name (the wordmark,
 * the tab title, "Ask the {name} team"); `slug` is the lowercase id behind
 * the repo config file (`{slug}.json`) and in-container variables
 * (`{SLUG}_APP`). Both come from GET /api/v1/meta, never from code.
 */
export type Product = { name: string; slug: string }

/** Used until meta has answered, and by Storybook, which has no session. */
export const fallbackProduct: Product = { name: 'Airstrip', slug: 'airstrip' }

export const ProductContext = createContext<Product>(fallbackProduct)

export function productOf(meta: Meta): Product {
  return { name: meta.productName || fallbackProduct.name, slug: meta.platform || fallbackProduct.slug }
}

export function useProduct(): Product {
  return useContext(ProductContext)
}

/** Sets the tab title to "{page} · {name}", or just the product name. */
export function usePageTitle(page?: string) {
  const { name } = useProduct()
  useEffect(() => {
    document.title = page ? `${page} · ${name}` : name
  }, [page, name])
}
