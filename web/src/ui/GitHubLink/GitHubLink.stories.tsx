import type { Meta, StoryObj } from '@storybook/react-vite'
import { BranchLink, CommitLink, RepoLink } from './GitHubLink'

const meta = {
  title: 'Primitives/GitHubLink',
  component: CommitLink,
  parameters: { layout: 'padded' },
  args: { repo: 'fufild/sandbox-echo', sha: '35d0dee0c6f2a1b9e4d7c3f8a2b1c0d9e8f7a6b5' },
} satisfies Meta<typeof CommitLink>

export default meta
type Story = StoryObj<typeof meta>

export const Commit: Story = {}

export const AllThree: Story = {
  render: (args) => (
    <div className="row row--wrap" style={{ gap: 14 }}>
      <RepoLink repo={args.repo} />
      <BranchLink repo={args.repo} branch="main" />
      <CommitLink repo={args.repo} sha={args.sha} />
      <span className="small dim">
        in running text: pushed <CommitLink repo={args.repo} sha={args.sha} /> to <BranchLink repo={args.repo} branch="main" />
      </span>
    </div>
  ),
}

export const NoRepoKnown: Story = { args: { repo: '' } }
