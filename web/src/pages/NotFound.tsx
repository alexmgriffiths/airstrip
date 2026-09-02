import { Empty } from '../components/Notice'

export function NotFound() {
  return (
    <div className="page page--narrow">
      <Empty
        title="Nothing at this address"
        body="The page you followed doesn't exist, or the app it pointed to was deleted."
        action={{ to: '/', label: 'Back to apps' }}
      />
    </div>
  )
}
