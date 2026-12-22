# Privacy notice template

A starting point for the notice you give the people who use your installation. It describes what the
software does; **you** decide and add how your organization uses it (purposes, legal basis, contacts,
how long you keep backups). Have it checked by whoever handles data protection in your organization:
this template is not legal advice.

Replace everything in `[brackets]`, delete the optional parts you do not use, and keep it in step with
your settings (retention, email, storage, integrations). Publish it where your members can find it, for
example on your intranet. The app shows a short summary of its own under **Settings → About → Privacy**.
To link your notice from there, an owner enters its address in **Admin → Workspace settings → Privacy
notice link**. Everyone then sees a link to it on that page, on the web, desktop and mobile apps.

---

## Privacy notice for [Product name]

[Organization] runs [Product name] on [its own servers / servers rented from Provider, in Country] for
internal communication. This notice explains what is stored, who can see it, and what you can do.

### Who runs it

[Organization, address]. Contact for privacy questions: [email].
The software was bought from [vendor] as source code. [Vendor] does not run it, has no access to it, and
receives no data from it.

### What is stored

- **Your account**: email address, name, and what you add to your profile (title, photo, time zone,
  language, status).
- **What you post**: messages, files, reactions, and edits. Edited and deleted messages are replaced;
  earlier versions are not kept in the app (see Backups below).
- **How you use it**: which conversations you belong to, what you have read, your notification
  settings, drafts, saved messages and reminders.
- **Sign-ins**: for each signed-in device, the kind of app (web, desktop or mobile), a device name
  the app reports, and when it was last used.
- **Audit log**: security-relevant actions (sign-ins and failed sign-ins, changes to members and
  settings, and similar) with the time and a shortened IP address (the last part removed). It never
  contains message text.
- **Technical logs**: kept for [period]. They contain no message text; email addresses, IP addresses
  and tokens in them are masked.

Data is stored in a database and on disk [or: in object storage at Provider]. Connections to it are
encrypted (HTTPS). The software does not encrypt messages or files a second time inside the database;
they are protected by the security of the server.

### Who can see what

- **Public channels**: every member of the workspace [guests: only the channels they were added to].
- **Private channels, direct messages and group messages**: only their members.
- **Administrators** manage members, channels and settings. They **cannot** read private channels,
  direct messages or group messages. For private channels they see only the name and size, not the
  messages or the member list.
- **Compliance export and legal hold**: this version has no such function. [If a later version adds
  one, it is a separate permission nobody has by default, its use is logged, and you will be told in the
  app before it is switched on.]
- People with direct access to the server or the database (system administrators at [Organization]
  [and Provider]) can technically read stored data. [Describe who has that access and the rules for it.]

### How long it is kept

[Choose one]
- Messages and files are kept until they are deleted.
- Messages and files are deleted permanently [N] days after they are posted. Some channels keep them for
  a different time; the channel details show it.

Backups are kept for [N] days [where]. A message deleted in the app remains in backups made before the
deletion until those backups expire.

When an account is closed, [describe your process]. On request, all messages a person posted can be
deleted (an administrator runs a command on the server).

### Services outside [Organization]

[Keep the ones you use; delete the others.]

- **Email** is sent through [provider] for invitations and password resets.
- **Files** are stored at [object storage provider, region].
- **Link previews**: when a message contains a link, the server fetches that page to show its title and
  image. The page's owner sees a request from our server, not from you. [An administrator can switch this
  off.]
- **AI apps**: [Delete if AI apps are off.] You may connect an AI app of your own choice to your
  account. The app reads [the conversations you can read | only the public channels you are in] [and can
  send messages for you, marked "Sent via" the app], and sends what it reads to the AI service it uses.
  That service is outside [Organization] and is not chosen by us. Administrators see which apps are used
  and how often, not your conversations. You can see what your apps did and disconnect them in
  **Settings → AI apps**.
- **Integrations**: [list the bots, webhooks and slash commands you use]. A bot receives the messages of
  the conversations it has been added to, and nothing else; a slash command receives only what was typed
  after the command, who ran it and where.

### Your choices

- Notification previews can be turned off in your settings [or have been turned off for everyone].
- You can see and sign out your devices in **Settings → Security**.
- [How to request a copy, correction or deletion of your data, and who answers.]

[Date of this notice]
