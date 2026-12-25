import { Component } from 'react'

type Props = { resetKey: string; children: React.ReactNode }

/** 页面渲染出错时只换掉这一块，不让整站变黑；换到别的页面（resetKey 变了）自动恢复。 */
export class PageBoundary extends Component<Props, { error: Error | null }> {
  state = { error: null as Error | null }

  static getDerivedStateFromError(error: Error) {
    return { error }
  }

  componentDidUpdate(prev: Props, before: { error: Error | null }) {
    // 出错前就换了页的不算：那是新页面自己刚出的错，清掉会反复重试
    if (before.error && prev.resetKey !== this.props.resetKey) this.setState({ error: null })
  }

  render() {
    const { error } = this.state
    if (!error) return this.props.children
    return (
      <div className="page">
        <div className="empty" role="alert">
          <p className="empty__title">这个页面出错了</p>
          <p>{error.message}</p>
          <button type="button" className="btn btn--primary" onClick={() => window.location.reload()}>
            刷新页面
          </button>
        </div>
      </div>
    )
  }
}
