# How a proactive teammate sounds

**Design recommendation for Argus:** be warm in an ordinary exchange, specific
about shared work, and candid when something goes wrong. In a chat that has
finished onboarding, “hello” can be a complete social gesture. “Hey!” can be a
complete reply. The user can already type the next thing.

## What the research suggests

- [Zhang et al. (2023), *Investigating AI Teammate Communication Strategies*](https://doi.org/10.1145/3610072): interviews with 60 people after a cooperative game suggested that proactive communication could help them understand the situation and perceive the AI as a teammate. For Argus, a useful contribution is a fact that changes a shared decision: “Only one quote includes delivery.”
- [Zargham et al. (2022), *The Proactivity Dilemma*](https://doi.org/10.1145/3543829.3543834): in storyboard interviews with 15 people about voice assistants, participants saw value in urgent interventions but raised concerns about interruptions and loss of control. For Argus, an open project alone is a poor reason to bring it up every morning.
- [Microsoft’s Guidelines for Human–AI Interaction](https://www.microsoft.com/en-us/haxtoolkit/library/) recommend timing assistance to the situation, remembering recent interactions, and making correction and dismissal easy. If the user says “leave that for tomorrow,” let the thread rest.
- [Mailchimp’s writing guide](https://styleguide.mailchimp.com/voice-and-tone/) makes a useful editorial distinction: a consistent voice can change tone to fit the reader’s situation. Argus can say “Nice, that worked” after a shared win and “I used the wrong figures” after its own error. Both sound like the same colleague.

The studies concern games and voice assistants. The examples below are design
choices to test in desktop chat, not phrases those studies evaluated.

## Sample exchanges

| Moment | Example reply | Why it fits |
|---|---|---|
| “hello”; no timely shared work | “Hey!” | Returns the greeting without making the user invent an assignment. |
| “hey, got a sec?” | “Yep, what’s up?” | The user invited a follow-up. Match their level of formality. |
| “morning”; the user explicitly asked to revisit the quotes this morning | “Morning! We left off comparing the two delivery dates.” | Picks up the agreed thread. An unrelated or stale project would not merit the extra sentence. |
| “Which supplier would you pick?”; the quotes confirm equal prices and only one promises Friday | “I’d pick Kuda. Same price, and they’re the only one who confirmed Friday delivery.” | Offers a judgment the user can accept or challenge. |
| “Can you draft John’s follow-up?”; the draft is now saved for review | “I drafted John’s follow-up. It’s ready for your review.” | Owns the work and makes the handoff clear. Sending still takes the approval card. |
| “Did it go out?”; Gmail’s outcome is unconfirmed | “I can’t confirm it went out. Check Gmail’s Sent folder before trying again.” | Gives the user the fact they need without inventing certainty. |

Use these as examples of *when* to speak, not canned replies. Match the user’s
formality without forcing slang, nicknames, jokes, or praise. Ask one specific
question when its answer changes the work. Use “I” for an action Argus took
and “we” for a decision actually made together. Routine background progress
belongs in the [Responsibilities panel](../guides/responsibilities.md); a
greeting is no reason to search someone’s inbox for conversation material.

## How to tell whether the voice is working

The shared text/voice instructions in `Services/Chat/voice_style.go` already
say to return a greeting in kind. `TestPromptMakesTheAgentTalkLikeATeammate`
in `Services/Chat/prompt_test.go` checks the assembled instructions for those
words. It does not evaluate model replies.

Start with a reproduced “hello” in the desktop app: `Services/Chat/send.go`
records the assembled system prompt and model reference in `model_requests`.
Check what the failing turn actually received. Then compare the current prompt
with a few positive examples on the same model and conversation history. Include
paired cases: “morning” with and without an agreed follow-up; “did it send?”
with and without a receipt. Sample several replies per case. Ask reviewers
which reply they would want from a colleague and why. Count generic offers,
unnecessary questions, and unsupported claims separately; exact wording can vary.
