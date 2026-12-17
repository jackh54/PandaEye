import { formatNumber, seg } from "../../lib/format";
import type { ReviewItem } from "../../lib/pandaeye";
import type { Session } from "../../lib/session";
import { ActionBadge, CheckName, Csrf, EmptyRow, PageHeader, PlayerLink, TableWrap, Time } from "../components";
import { Layout, type Flash } from "../layout";

export const REVIEW_LIMIT = 10;
export const REVIEW_SKIP_DAYS = 7;

export function ReviewPage(props: { nonce: string; session: Session; items: ReviewItem[]; flash?: Flash | null }) {
  return (
    <Layout title="Review" nonce={props.nonce} session={props.session} active="review" flash={props.flash}>
      <PageHeader title="Review" />
      <p>
        Watch the player (replay clip or spectate). Cheating = Confirm, Clean = Overturn, Unsure = hide for 7 days. In shadow mode this
        records a label only; it does not punish anyone.
      </p>
      <TableWrap label="Players to review">
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Player</th>
              <th scope="col">When</th>
              <th scope="col">Action</th>
              <th scope="col">Combat checks</th>
              <th scope="col">Reason</th>
              <th scope="col" class="num">
                Score
              </th>
              <th scope="col" class="num">
                Verdicts (7 d)
              </th>
              <th scope="col">Review</th>
            </tr>
          </thead>
          <tbody>
            {props.items.length ? (
              props.items.slice(0, REVIEW_LIMIT).map((item) => {
                const v = item.verdict;
                return (
                  <tr>
                    <td>
                      <PlayerLink uuid={v.playerUuid} name={v.playerName} />
                    </td>
                    <td>
                      <Time value={v.createdAt} />
                    </td>
                    <td>
                      <ActionBadge action={v.action} />
                    </td>
                    <td>
                      {item.combatChecks.length ? (
                        <ul class="inline-list">
                          {item.combatChecks.map((id) => (
                            <li>
                              <CheckName id={id} />
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <span class="muted">—</span>
                      )}
                    </td>
                    <td>{v.reason || <span class="muted">—</span>}</td>
                    <td class="num">{formatNumber(v.score, 1)}</td>
                    <td class="num">{formatNumber(item.playerVerdicts7d)}</td>
                    <td>
                      <a href={`/verdicts/${seg(v.id)}?from=review`} class="btn btn-small btn-primary">
                        Review
                      </a>
                      <form method="post" action="/review/skip" class="inline-form">
                        <Csrf token={props.session.csrf} />
                        <input type="hidden" name="player" value={v.playerUuid} />
                        <button type="submit" class="btn btn-small">
                          Unsure
                        </button>
                      </form>
                    </td>
                  </tr>
                );
              })
            ) : (
              <EmptyRow cols={8}>Nothing to review. New combat flags appear here within a day.</EmptyRow>
            )}
          </tbody>
        </table>
      </TableWrap>
    </Layout>
  );
}
