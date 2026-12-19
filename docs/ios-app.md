# The iPhone and iPad app (Watchglass)

Every release, GitHub Actions builds the iOS app, signs it with Amax's Apple
account and sends it to **TestFlight**. Anyone invited there installs it from
Apple's TestFlight app, and it updates itself like a normal app. The workflow
is `.github/workflows/ios-testflight.yml`. It runs after each release and can
be started by hand (Actions > iOS TestFlight > Run workflow).

Until the five secrets below are set, the workflow skips the upload and says
which secrets are missing. The release still has the unsigned
`…-ios-unsigned.ipa` as before. That file can't be installed on a phone by
itself.

## One-time setup (about 30 minutes, no Mac needed)

### 1. Apple Developer Program

Enrol at <https://developer.apple.com/programs/enroll/> (£79 / $99 a year).
To show **Amax** as the seller, enrol as an organisation. That needs Amax's
D-U-N-S number and can take a few days. Enrolling as an individual is quicker,
but then your own name is shown as the seller.

### 2. Register the app's ID

developer.apple.com > Account > Certificates, Identifiers & Profiles >
Identifiers > **+** > App IDs > App:

- Description: `Watchglass`
- Bundle ID: **Explicit**, `uk.co.amax.amaxVms`
- Capabilities: leave the defaults.

### 3. Create the app in App Store Connect

<https://appstoreconnect.apple.com> > Apps > **+** > New App:

- Platform iOS, name `Watchglass`. Names are unique across the whole App
  Store. If it's taken, use `Watchglass VMS` or similar. The name under the
  icon on the phone stays "Watchglass" either way.
- Bundle ID: the one from step 2. SKU: `watchglass`. Full access.

### 4. App Store Connect API key

App Store Connect > Users and Access > Integrations > App Store Connect API >
Team Keys > **+**. Name it `GitHub Actions`, with access **Admin** (it needs to
create the signing profile, which App Manager keys can't always do). Download
the `.p8` file. You can only download it once. Note the **Key ID** and the
**Issuer ID** shown above the list.

### 5. Distribution certificate

Open Git Bash on Windows (it comes with Git), or Terminal on a Mac, in the
repository folder:

```bash
packaging/ios/apple-signing.sh request
```

This makes a private key and a request file in `~/watchglass-signing`. On
developer.apple.com > Certificates > **+** > **Apple Distribution**, upload
`distribution.certSigningRequest` and download the `.cer` file. Then run:

```bash
packaging/ios/apple-signing.sh p12 ~/Downloads/distribution.cer
```

Keep the `~/watchglass-signing` folder somewhere safe (for example in a
password manager). The certificate lasts a year.

### 6. GitHub secrets

GitHub > Bucifer6/Amax-VMS > Settings > Secrets and variables > Actions >
New repository secret, five times:

| Secret | Value |
| --- | --- |
| `ASC_KEY_ID` | Key ID from step 4 |
| `ASC_ISSUER_ID` | Issuer ID from step 4 |
| `ASC_KEY_P8` | The whole text of the `.p8` file, including the BEGIN/END lines |
| `IOS_DIST_P12_BASE64` | Contents of `IOS_DIST_P12_BASE64.txt` (step 5) |
| `IOS_DIST_P12_PASSWORD` | Contents of `IOS_DIST_P12_PASSWORD.txt` (step 5) |

### 7. First build and testers

Actions > iOS TestFlight > Run workflow. It takes about 15–25 minutes. Apple
then processes the build for another 5–30 minutes. In App Store Connect >
your app > TestFlight:

- Answer the export compliance question if asked. The app declares that it
  only uses standard encryption (HTTPS/TLS), so usually it isn't asked.
- **Internal testing**: add up to 100 people who are users in your App Store
  Connect team. No Apple review is needed.
- **External testing** (anyone with an email address or a public link):
  the first build goes through a short Beta App Review. Give the reviewer a
  demo server address and a viewer account, or they can't sign in.

Testers install **TestFlight** from the App Store and accept the invite. TestFlight
builds stop working after 90 days, and each release uploads a new one.

## Yearly upkeep

- The distribution certificate expires after a year. Repeat step 5 and update
  the two `IOS_DIST_P12_*` secrets. The profile is remade automatically.
- Apple raises the Xcode version it accepts each spring. The workflow runs on
  `macos-26` (Xcode 26). Move it to the next image when Apple asks.

## What works differently on iPhone

- **Finding servers on the LAN**: iOS blocks the broadcast the app uses to
  find servers unless Apple grants the *multicast networking* entitlement
  (<https://developer.apple.com/contact/request/networking-multicast>). Until
  then, type the server address on the sign-in page, or use the relay address
  for remote viewing.
- **Alarm notifications** only arrive while the app is open, because there is
  no push service yet.
- The app keeps the same bundle ID as the other apps (`uk.co.amax.amaxVms`),
  so the name change to Watchglass doesn't affect upgrades.

## Later: the App Store

The same build can be sent for App Store review from App Store Connect. Apple
expects a privacy policy URL, screenshots, and a demo server login for the
reviewer. For staff-only use, TestFlight or *Unlisted App Distribution* (a
link that only works for people you give it to) are simpler.
