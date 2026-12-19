import { type Message, linkPreviewsOf } from '@app/client-sdk';

/** Text previews of the links in a message (PRD 3.3), added by the server shortly after sending. */
export function LinkPreviews({ m }: { m: Pick<Message, 'meta'> }) {
  const list = linkPreviewsOf(m);
  if (list.length === 0) return null;
  return (
    <div className="lp-list">
      {list.map((p) => (
        <div key={p.url} className="lp" data-testid="link-preview">
          {p.site_name && <div className="lp-site">{p.site_name}</div>}
          <a className="lp-title" href={p.url} target="_blank" rel="noopener noreferrer nofollow">{p.title || p.url}</a>
          {p.description && <div className="lp-desc">{p.description}</div>}
        </div>
      ))}
    </div>
  );
}
