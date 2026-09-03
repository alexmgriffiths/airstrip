import { EmptyState } from '../ui/Feedback/Feedback'

export function NotFound() {
  return (
    <div className="page page--narrow">
      <EmptyState title="Nothing here" body="That address doesn't match anything in Runway." action={{ to: '/', label: 'Back to apps' }} />
    </div>
  )
}
