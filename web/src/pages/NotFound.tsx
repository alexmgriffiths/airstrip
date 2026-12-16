import { useProduct } from '../lib/product'
import { EmptyState } from '../ui/Feedback/Feedback'

export function NotFound() {
  const { name } = useProduct()
  return (
    <div className="page page--narrow">
      <EmptyState title="Nothing here" body={`That address doesn't match anything in ${name}.`} action={{ to: '/', label: 'Back to apps' }} />
    </div>
  )
}
