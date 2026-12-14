import { CommonModule } from "@angular/common";
import { HttpClient, HttpClientModule } from "@angular/common/http";
import { ChangeDetectorRef, Component, DestroyRef, OnInit, TrackByFunction, inject } from "@angular/core";
import { takeUntilDestroyed } from "@angular/core/rxjs-interop";
import { FormsModule, ReactiveFormsModule } from "@angular/forms";
import { ActivatedRoute, Router, RouterModule } from "@angular/router";
import { SwPush } from "@angular/service-worker";
import { ConnectError } from "@bufbuild/connect";
import { browserSupportsWebAuthn, browserSupportsWebAuthnAutofill, startAuthentication } from '@simplewebauthn/browser';
import { PublicKeyCredentialRequestOptionsJSON } from '@simplewebauthn/typescript-types';
import { AuthType, LoginResponse, RequiredMFAKind } from "@tierklinik-dobersberg/apis";
import { first, firstValueFrom } from "rxjs";
import { AUTH_SERVICE, NOTIFY_SERVICE } from "src/app/clients";
import { TkdAvatarComponent } from "src/app/components/avatar";
import { TkdButtonDirective } from "src/app/components/button";
import { ConfigService } from "src/app/config.service";
import { SecurityCodeComponent } from "src/app/shared/security-code/security-code.component";
import { ProfileService } from "src/services/profile.service";

interface LoggedInUser {
  id: string;
  displayName: string;
  avatarUrl: string;
  username: string;
  hasWebauthn?: boolean;
}

interface LoggedInUserHistory {
  users: LoggedInUser[];
}

type States = 'user-select' | 'username-input' | 'password-input' | 'totp-input';
const allStates: States[] = [
  'user-select',
  'username-input',
  'password-input',
  'totp-input'
]

function isValidState(s: any): s is States {
  return allStates.includes(s)
}

@Component({
  standalone: true,
  templateUrl: './login.component.html',
  imports: [
    FormsModule,
    ReactiveFormsModule,
    CommonModule,
    RouterModule,
    SecurityCodeComponent,
    HttpClientModule,
    TkdButtonDirective,
    TkdAvatarComponent,
  ]
})
export class LoginComponent implements OnInit {
  private readonly client = inject(AUTH_SERVICE);
  private readonly notifyService = inject(NOTIFY_SERVICE);
  private readonly profile = inject(ProfileService);
  private readonly router = inject(Router);
  private readonly currentRoute = inject(ActivatedRoute)
  private readonly cdr = inject(ChangeDetectorRef)
  private readonly http = inject(HttpClient);
  private readonly destroyRef = inject(DestroyRef);
  private readonly swPush = inject(SwPush);

  readonly config = inject(ConfigService).config;

  set display(s: States) {
    this._display = s

    this.prepareWebAuthnLogin();

    this.router.navigate([], {
      queryParams: {
        s: this._display,
      },
      queryParamsHandling: 'merge',
    })
  }
  get display(): States {
    return this._display
  }
  private _display: States = 'username-input';

  username = '';
  password = '';
  code = '';
  loginErrorMessage = '';
  rememberMe = true;
  loggedInUsers: LoggedInUser[] = [];
  abortController = new AbortController();

  webauthnSupport = browserSupportsWebAuthn();
  autofillSupported = false;

  /**
   * WebAuthn login options requested in advance.
   *
   * Safari (and thus every browser on iOS) only allows WebAuthn requests in
   * direct response to a user gesture. Fetching the options from the server
   * after the user tapped the button may lose that gesture, so the options
   * are fetched as soon as the login step is displayed and the button calls
   * WebAuthn directly.
   *
   * The server keeps a single login session per browser (login_session
   * cookie), so there's always only one set of options which is used for both,
   * passkey autofill and the button.
   */
  private webauthnOptions: PublicKeyCredentialRequestOptionsJSON | null = null;

  /** The username the current webauthnOptions are prepared for ('' = discoverable login). */
  private webauthnOptionsKey: string | null = null;

  /** Serializes the requests for login options so the last response always matches the session cookie. */
  private webauthnPrepareQueue: Promise<void> = Promise.resolve();

  /** Whether the "login with your device" button can be used. */
  passkeyLoginReady = false;

  private initialized = false;

  /** Refreshes webauthnOptions before the server-side session expires. */
  private webauthnRefreshTimer: ReturnType<typeof setTimeout> | null = null;

  /**
   * Whether a WebAuthn login is in progress (the passkey prompt is open or the
   * response is being verified). Options must not be refreshed meanwhile since
   * that would replace the server session in use.
   */
  private webauthnBusy = false;

  trackLoggedInUsers: TrackByFunction<LoggedInUser> = (_, user) => user.id;

  private state = '';
  selectedUser: LoggedInUser | null = null;

  async ngOnInit() {
    this.destroyRef.onDestroy(() => this.clearWebAuthnRefresh());

    this.currentRoute.queryParamMap
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe(params => {
        const s = params.get("s")
        if (isValidState(s)) {
          this._display = s

          this.prepareWebAuthnLogin();
          this.cdr.markForCheck();
        }
      })

    this.autofillSupported = await browserSupportsWebAuthnAutofill();

    try {
      const state = localStorage.getItem("loggedInUsers");
      if (!!state) {
        const parsed: LoggedInUserHistory = JSON.parse(state);
        this.loggedInUsers = parsed.users || [];
      }

      if (this.loggedInUsers.length > 0) {
        this.display = 'user-select';
      }
    } catch (err) {
      this.display = 'username-input';
      console.error(err)
    }

    // From now on, prepare WebAuthn login options whenever the displayed step
    // changes and offer passkeys via autofill if supported.
    this.initialized = true;
    this.prepareWebAuthnLogin();
  }

  chooseDifferentAccount() {
    this.selectedUser = null;
    this.username = '';
    if (this.display === 'user-select') {
      this.display = 'username-input';
    } else {
      this.display = this.loggedInUsers.length > 0 ? 'user-select' : 'username-input';
    }
  }

  /**
   * Prepares WebAuthn login options for the currently displayed step and
   * starts passkey autofill (conditional mediation) if the browser supports
   * it. Autofill never logs in automatically, the user has to pick a passkey.
   */
  private prepareWebAuthnLogin() {
    if (!this.initialized || !this.webauthnSupport) {
      return;
    }

    let key: string;
    switch (this.display) {
      case 'user-select':
      case 'username-input':
        key = '';
        break;
      case 'password-input':
        key = this.username;
        break;
      default:
        // keep whatever is pending (e.g. while entering a TOTP code).
        return;
    }

    if (key === this.webauthnOptionsKey) {
      return;
    }

    this.webauthnOptionsKey = key;
    this.webauthnOptions = null;
    this.passkeyLoginReady = false;
    this.clearWebAuthnRefresh();

    this.webauthnPrepareQueue = this.webauthnPrepareQueue.then(async () => {
      // skip if superseded while waiting for a previous request.
      if (this.webauthnOptionsKey !== key) {
        return;
      }

      let options: PublicKeyCredentialRequestOptionsJSON;
      try {
        const response: any = await firstValueFrom(this.http.post(`/webauthn/login/begin/${encodeURIComponent(key)}`, {}, {
          withCredentials: true,
        }));

        options = response.publicKey;
      } catch (err) {
        // e.g. the user does not have any passkeys registered.
        console.error('failed to prepare webauthn login', err);
        return;
      }

      if (this.webauthnOptionsKey !== key) {
        return;
      }

      this.webauthnOptions = options;
      this.passkeyLoginReady = key !== '';
      this.cdr.markForCheck();

      // refresh a minute before the server-side session expires.
      this.scheduleWebAuthnRefresh(Math.max((options.timeout || 300_000) - 60_000, 30_000));

      if (this.autofillSupported) {
        this.performWebAuthnLogin(options, true);
      }
    });
  }

  /**
   * The server session of prepared options expires after options.timeout, so
   * new options are fetched before that. A pending autofill request is
   * replaced with the new options.
   */
  private scheduleWebAuthnRefresh(delay: number) {
    this.clearWebAuthnRefresh();

    this.webauthnRefreshTimer = setTimeout(() => {
      this.webauthnRefreshTimer = null;

      // don't replace the session while it's in use, check again later.
      if (this.webauthnBusy) {
        this.scheduleWebAuthnRefresh(30_000);
        return;
      }

      this.webauthnOptionsKey = null;
      this.prepareWebAuthnLogin();
    }, delay);
  }

  private clearWebAuthnRefresh() {
    if (this.webauthnRefreshTimer !== null) {
      clearTimeout(this.webauthnRefreshTimer);
      this.webauthnRefreshTimer = null;
    }
  }

  private async performWebAuthnLogin(options: PublicKeyCredentialRequestOptionsJSON, useBrowserAutofill: boolean) {
    let finished = false;

    // A pending autofill request does not count as busy, it's replaced on refresh.
    let setBusy = !useBrowserAutofill;
    if (setBusy) {
      this.webauthnBusy = true;
    }

    try {
      const creds = await startAuthentication(options, useBrowserAutofill);

      // The server session is consumed by the finish request.
      finished = true;
      setBusy = true;
      this.webauthnBusy = true;

      const result = await firstValueFrom(this.http.post<any>('/webauthn/login/finish', creds, {
        withCredentials: true,
        params: {
          redirect: this.currentRoute.snapshot.queryParamMap.get("redirect") || ''
        }
      }));

      await this.onLoginSuccess(result.redirectTo, true);
    } catch (err: any) {
      if (setBusy) {
        this.webauthnBusy = false;
      }

      // Each new WebAuthn request aborts the pending one (e.g. autofill is
      // aborted when the button is used). That's expected.
      if (err?.name === 'AbortError') {
        return;
      }

      console.error(err);

      // Autofill failures without user interaction are only logged.
      if (!useBrowserAutofill || finished) {
        // HttpErrorResponse carries the plain-text error of the server in err.error
        this.loginErrorMessage = typeof err?.error === 'string' && err.error
          ? err.error
          : (err?.message || String(err));
      }

      // Prepare new options for another attempt, unless an autofill request
      // failed on its own (to avoid retrying in a loop).
      if (!useBrowserAutofill || finished) {
        this.webauthnOptionsKey = null;
        this.prepareWebAuthnLogin();
      }

      this.cdr.markForCheck();
    }
  }

  selectKnownAccount(user: LoggedInUser) {
    this.username = user.username;
    this.selectedUser = user;
    this.display = 'password-input';
  }

  removeAccount(user: LoggedInUser) {
    const newUsers = this.loggedInUsers.filter(u => u.id !== user.id);
    localStorage.setItem("loggedInUsers", JSON.stringify({
      users: newUsers,
    }))

    this.loggedInUsers = newUsers;
    if (this.loggedInUsers.length === 0) {
      this.display = 'username-input';
    }
  }

  private addLoggedInUser(usr: LoggedInUser) {
    const usersString: string = localStorage.getItem("loggedInUsers") || '{"users": []}';
    const users: LoggedInUserHistory = JSON.parse(usersString);

    if (users.users.some(u => u.id === usr.id)) {
      return;
    }

    users.users.push(usr)
    localStorage.setItem("loggedInUsers", JSON.stringify(users));
  }

  private async onLoginSuccess(redirectTo?: string, hasWebauthn?: boolean) {
    await this.profile.loadProfile();

    if (this.rememberMe) {
      const profile = await firstValueFrom(this.profile.profile)
      this.addLoggedInUser({
        id: profile!.user!.id,
        username: profile!.user!.username,
        displayName: profile?.user?.displayName || profile?.user?.username || '',
        avatarUrl: `/avatar/${profile!.user!.id}`,
        hasWebauthn,
      })
    }


    if (!!redirectTo) {
      window.location.replace(redirectTo);

      return
    }

    await this.router.navigate(['/welcome']);
  }

  loginUsingWebAuthn() {
    // Must call WebAuthn synchronously from the click handler, see webauthnOptions.
    if (!this.webauthnOptions) {
      return;
    }

    this.loginErrorMessage = '';
    this.performWebAuthnLogin(this.webauthnOptions, false);
  }

  async submit() {
    if (this.display === 'username-input') {
      this.selectedUser = this.loggedInUsers.find(user => user.username === this.username) || null;
      this.display = 'password-input';
      return
    }

    try {
      let result: LoginResponse;
      if (this.display === 'password-input') {
        result = await this.client.login({
          authType: AuthType.PASSWORD,
          auth: {
            case: 'password',
            value: {
              password: this.password,
              username: this.username,
            }
          },
          requestedRedirect: this.currentRoute.snapshot.queryParamMap.get("redirect") || '',
        })
      } else if (this.display === 'totp-input') {
        result = await this.client.login({
          authType: AuthType.TOTP,
          auth: {
            case: 'totp',
            value: {
              code: this.code,
              state: this.state,
            }
          },
          requestedRedirect: this.currentRoute.snapshot.queryParamMap.get("redirect") || '',
        })
      } else {
        return;
      }

      if (result.response.case === "accessToken") {
        this.onLoginSuccess(result.redirectTo);
      } else {
        if (result.response.case === 'mfaRequired') {
          switch (result.response.value.kind) {
            case RequiredMFAKind.REQUIRED_MFA_KIND_TOTP:
              this.state = result.response.value.state;
              this.code = '';
              this.display = 'totp-input'
              break;

            default:
              throw new Error('unsupported mfa kind')
          }
        }
      }
    } catch (err) {
      const connectErr = ConnectError.from(err);

      this.loginErrorMessage = connectErr.rawMessage;
    }
  }
}
