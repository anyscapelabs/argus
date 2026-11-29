# Give an agent a responsibility

A responsibility gives an agent a finish line. For example, “Find five local
suppliers and save one brief for each” is complete when the agent can show five
results. For “send me the inventory every Monday,” use a [routine](scheduler.md).

## Start and track a goal

1. In **Settings → My Profile**, turn on **Responsibilities**. It is off by default.
2. In the agent’s chat, ask for a specific outcome. A direct request can start
   immediately. If the agent suggests a goal, it appears as **Suggested goal**
   and waits for you to select **Accept**.
3. Select **Responsibility created** under the reply, or open the agent’s right
   panel and choose **Responsibilities**. **View details** shows the success
   criteria, run history, and saved results. **View result** opens the details
   of a completed goal.

The agent works while Argus is running, including in the tray. You can **Pause**
and **Resume** a goal, or choose **Cancel responsibility** in its details to
stop it permanently. Progress, retries, waiting, and completion update the panel.
Chat gets a notice when the goal needs your attention, an approved action has
an outcome, or the goal is cancelled. After five notices for an agent in an
hour, further updates fold into a digest. An update to an existing card does
not add an unread message.

## Wait for a reply or a date

With Gmail connected to the agent, try “Follow up with john@example.com in
three days if he hasn’t replied; draft the email for my review.” The goal can
wake on a matching sender or thread, or at the requested time. While it waits,
Argus checks Gmail history at most once every five minutes. This check uses
message IDs, thread IDs, and sender metadata; it does not fetch message bodies
or ask the model whether anything changed. Paused goals do not trigger polls.

## Review an email

A silent run can prepare an email. Sending it requires a single-use approval.
Review **From**, **To**, **Cc**, the subject, and the body in the chat card or
goal details. **Send** authorizes that draft only (up to 25 recipients across To
and Cc). **Deny** leaves the email unsent and the goal can continue. Pending
approvals expire after seven days; pausing or cancelling revokes them.

After a send, **Sent** means Argus has stored a Gmail message ID. **Failed**
means the send failed. **Unconfirmed** means Argus could not establish whether
Gmail sent it: check the sending account’s Sent folder before resuming the
goal. Restarting Argus restores the card from the recorded outcome and does
not send the email again.

## When a goal is not progressing

- **Waiting:** the next scheduled time or a matching event makes the goal
  eligible. If the device is offline or the agent is busy, due work waits.
- **Needs your attention:** read the chat notice and run history. For example,
  reconnect Gmail, or choose a model with known input and output prices, then
  select **Resume**. After three consecutive unsuccessful runs, the agent stops
  trying until you resume it.
- **In progress:** each reported unit needs its own saved artifact or confirmed
  action belonging to the goal. A model saying “done” does not complete it.
  Open **Results** in the details to inspect the evidence.

The engine allows 10 open goals per agent and 50 per account. A deadline
defaults to 30 days and can be at most 90 days. Each goal can run up to 20 times
per UTC day, at least 15 minutes apart. One run per agent and two across the app
can execute at once. Each run is limited to 60 seconds, 8 model rounds, 15
tool calls, and $0.10 of model spend; the daily ceilings are $1 per goal and $5
per account. See `Services/Responsibility/limits.go` for the enforced limits.

For implementation details, see the [storage](../reference/storage.md#responsibilities)
and [events](../reference/events.md#responsibilities) references.
