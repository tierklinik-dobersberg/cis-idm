import { CommonModule } from '@angular/common';
import { HttpClient, HttpClientModule } from '@angular/common/http';
import { ChangeDetectionStrategy, ChangeDetectorRef, Component, DestroyRef, OnInit, TrackByFunction, inject } from '@angular/core';
import { FormsModule, ReactiveFormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { ConnectError } from '@bufbuild/connect';
import { startRegistration } from '@simplewebauthn/browser';
import { PublicKeyCredentialCreationOptionsJSON } from '@simplewebauthn/typescript-types';
import { EnrollTOTPResponseStep1, RegisteredPasskey } from '@tierklinik-dobersberg/apis';
import { firstValueFrom } from 'rxjs';
import { SELF_SERVICE } from 'src/app/clients';
import { TkdButtonDirective } from 'src/app/components/button';
import { SecurityCodeComponent } from 'src/app/shared/security-code/security-code.component';
import { ProfileService } from 'src/services/profile.service';

@Component({
  standalone: true,
  imports: [
    CommonModule,
    SecurityCodeComponent,
    FormsModule,
    ReactiveFormsModule,
    HttpClientModule,
    TkdButtonDirective,
    RouterLink
  ],
  templateUrl: './security-overview.component.html',
  changeDetection: ChangeDetectionStrategy.OnPush
})
export class SecurityOverviewComponent implements OnInit {
  cdr = inject(ChangeDetectorRef);
  profile$ = inject(ProfileService).profile;
  profileService = inject(ProfileService);
  selfService = inject(SELF_SERVICE);
  router = inject(Router);
  httpClient = inject(HttpClient);
  hasPublicKeyCreds = !!window.PublicKeyCredential;

  errMsg: string | null = null;

  enrollmentStep: EnrollTOTPResponseStep1 | null = null;
  code: string | null = null;
  recoveryCodes: string[] = [];
  disableTotpMode = false;
  passkeys: RegisteredPasskey[] = [];

  trackPassKey: TrackByFunction<RegisteredPasskey> = (_, key) => key.id;

  /**
   * WebAuthn registration options requested in advance.
   *
   * Safari (and thus every browser on iOS) only allows WebAuthn requests in
   * direct response to a user gesture. Fetching the options from the server
   * after the user clicked the button may lose that gesture, so the options
   * are fetched in advance and the button calls WebAuthn directly.
   */
  registrationOptions: PublicKeyCredentialCreationOptionsJSON | null = null;

  /** Refreshes registrationOptions before the server-side session expires. */
  private registrationRefreshTimer: ReturnType<typeof setTimeout> | null = null;

  /** Whether a registration is in progress, the session must not be replaced meanwhile. */
  private registering = false;

  constructor() {
    inject(DestroyRef).onDestroy(() => this.clearRegistrationRefresh());
  }

  async ngOnInit() {
    await this.loadDevices();
    await this.prepareWebAuthnRegistration();
  }

  private async prepareWebAuthnRegistration() {
    this.registrationOptions = null;
    this.clearRegistrationRefresh();

    if (!this.hasPublicKeyCreds) {
      return;
    }

    try {
      const response: any = await firstValueFrom(this.httpClient.post('/webauthn/registration/begin', {}));
      this.registrationOptions = response.publicKey;

      // refresh a minute before the server-side session expires.
      this.scheduleRegistrationRefresh(Math.max((response.publicKey?.timeout || 300_000) - 60_000, 30_000));
    } catch (err) {
      console.error('failed to prepare webauthn registration', err);
    }

    this.cdr.markForCheck();
  }

  private scheduleRegistrationRefresh(delay: number) {
    this.clearRegistrationRefresh();

    this.registrationRefreshTimer = setTimeout(() => {
      this.registrationRefreshTimer = null;

      // don't replace the session while it's in use, check again later.
      if (this.registering) {
        this.scheduleRegistrationRefresh(30_000);
        return;
      }

      this.prepareWebAuthnRegistration();
    }, delay);
  }

  private clearRegistrationRefresh() {
    if (this.registrationRefreshTimer !== null) {
      clearTimeout(this.registrationRefreshTimer);
      this.registrationRefreshTimer = null;
    }
  }

  async loadDevices() {
    try{
      const response = await this.selfService.getRegisteredPasskeys({})
      this.passkeys = response.passkeys;
      this.cdr.markForCheck();
    } catch(err) {
      console.error(err);
    }
  }

  async disableTotp() {
    if (!this.disableTotpMode) {
      this.disableTotpMode = true;
      this.cdr.markForCheck();

      return
    }

    try {
      await this.selfService.remove2FA({
        kind: {
          case: 'totpCode',
          value: this.code || '',
        }
      })

      await this.profileService.loadProfile();

      this.disableTotpMode = false;
      this.errMsg = null;
      this.code = null;
      this.cdr.markForCheck();

    } catch (err) {
      const connectErr = ConnectError.from(err);
      this.errMsg = connectErr.rawMessage;

      this.cdr.markForCheck();
    }
  }

  async removePasskey(id: string) {
    await this.selfService.removePasskey({id})
    await this.loadDevices();
  }

  async enableTotp() {
    try {

      if (this.enrollmentStep === null) {
        const res = await this.selfService.enroll2FA({
          kind: {
            case: "totpStep1",
            value: {}
          }
        })

        if (res.kind.case !== 'totpStep1') {
          throw new Error("unexpected server response")
        }

        this.enrollmentStep = res.kind.value;
      } else {
        const res = await this.selfService.enroll2FA({
          kind: {
            case: "totpStep2",
            value: {
              secret: this.enrollmentStep?.secret,
              secretHmac: this.enrollmentStep?.secretHmac,
              verifyCode: this.code || '',
            }
          }
        })

        if (res.kind.case !== 'totpStep2') {
          throw new Error('unexpected server response')
        }

        this.enrollmentStep = null;
        this.code = '';
        await this.profileService.loadProfile()
      }

      this.errMsg = null;
    } catch (err) {
      const connectErr = ConnectError.from(err);
      this.errMsg = connectErr.rawMessage;
    }

    this.cdr.markForCheck();
  }

  async generateRecoveryCodes() {
    try {
      let res = await this.selfService.generateRecoveryCodes({})
      this.recoveryCodes = res.recoveryCodes || [];

      await this.profileService.loadProfile();

    } catch (err) {
      const connectErr = ConnectError.from(err);
      this.errMsg = connectErr.rawMessage;
    }

    this.cdr.markForCheck();
  }

  async registerWebAuthN() {
    // Must call WebAuthn synchronously from the click handler, see registrationOptions.
    const options = this.registrationOptions;
    if (!options) {
      return;
    }

    this.registrationOptions = null;
    this.registering = true;
    this.errMsg = null;

    try {
      const credential = await startRegistration(options);

      await firstValueFrom(this.httpClient.post(`/webauthn/registration/finish`, credential));
      await this.loadDevices();
    } catch (err: any) {
      console.error(err);

      // HttpErrorResponse carries the plain-text error of the server in err.error
      this.errMsg = typeof err?.error === 'string' && err.error
        ? err.error
        : (err?.message || String(err));
    }

    this.registering = false;

    // registration options can only be used once.
    await this.prepareWebAuthnRegistration();
  }
}
