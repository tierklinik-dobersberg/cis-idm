import { CommonModule } from '@angular/common';
import { HttpClient, HttpClientModule } from '@angular/common/http';
import { ChangeDetectionStrategy, ChangeDetectorRef, Component, inject } from '@angular/core';
import { FormsModule, ReactiveFormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { ConnectError } from '@bufbuild/connect';
import { browserSupportsWebAuthn, startRegistration } from '@simplewebauthn/browser';
import { PublicKeyCredentialCreationOptionsJSON } from '@simplewebauthn/typescript-types';
import { L10nTranslateAsyncPipe } from 'angular-l10n';
import { firstValueFrom } from 'rxjs';
import { AUTH_SERVICE } from 'src/app/clients';
import { ConfigService } from 'src/app/config.service';
import { ProfileService } from 'src/services/profile.service';

@Component({
  selector: 'app-registration',
  standalone: true,
  imports: [
    CommonModule,
    FormsModule,
    ReactiveFormsModule,
    L10nTranslateAsyncPipe,
    HttpClientModule
  ],
  templateUrl: './registration.component.html',
  changeDetection: ChangeDetectionStrategy.OnPush
})
export class RegistrationComponent {
  client = inject(AUTH_SERVICE);
  profile = inject(ProfileService);
  router = inject(Router);
  config = inject(ConfigService).config;
  currentRoute = inject(ActivatedRoute);
  cdr = inject(ChangeDetectorRef);
  http = inject(HttpClient);

  webauthnSupported = browserSupportsWebAuthn();
  usePassword = !this.webauthnSupported;
  username = '';
  password = '';
  passwordRepeat = '';
  email = '';
  token = '';
  errorMessage = '';

  /**
   * WebAuthn registration options of the account created in the first step.
   *
   * Safari (and thus every browser on iOS) only allows WebAuthn requests in
   * direct response to a user gesture which may be lost while waiting for the
   * server. Since requesting the options already creates the account, they
   * cannot be fetched in advance. Instead, the first step creates the account
   * and a second button calls WebAuthn directly.
   */
  passkeyOptions: PublicKeyCredentialCreationOptionsJSON | null = null;

  ngOnInit() {
    const params = this.currentRoute.snapshot.queryParamMap;
    this.token = params.get("token") || "";
    this.email = params.get("mail") || "";
    this.username = params.get("name") || "";
  }

  async submit() {
    // The account has already been created, only the passkey is missing.
    if (this.passkeyOptions) {
      return;
    }

    if (!this.usePassword) {
      this.errorMessage = '';

      try {
        const payload: any = await firstValueFrom(this.http.post(`/webauthn/registration/begin`, {
          username: this.username,
          token: this.token,
        }, { withCredentials: true}))

        this.passkeyOptions = payload.publicKey;
      } catch(err) {
        this.errorMessage = this.formatError(err);
      }

      this.cdr.markForCheck();

      return
    }

    try {
      const result = await this.client.registerUser({
        registrationToken: this.token,
        password: this.password,
        username: this.username,
        email: this.email,
      })

      if (!result.accessToken) {
        throw new Error("unexpected response")
      }


      await this.profile.loadProfile();
      await this.router.navigate(['/profile'])

    } catch(err) {
      const connectErr = ConnectError.from(err);

      this.errorMessage = connectErr.rawMessage;
      this.cdr.markForCheck();
    }
  }

  async createPasskey() {
    // Must call WebAuthn synchronously from the click handler, see passkeyOptions.
    const options = this.passkeyOptions;
    if (!options) {
      return;
    }

    this.errorMessage = '';

    let response;
    try {
      response = await startRegistration(options);
    } catch (err) {
      // The server session is still valid so the user may try again.
      this.errorMessage = this.formatError(err);
      this.cdr.markForCheck();

      return
    }

    try {
      await firstValueFrom(this.http.post(`/webauthn/registration/finish`, response, {
        withCredentials: true
      }))
    } catch (err) {
      // The server session has been consumed, another attempt is not possible.
      this.passkeyOptions = null;
      this.errorMessage = this.formatError(err);
      this.cdr.markForCheck();

      return
    }

    await this.router.navigate(['/login'])
  }

  private formatError(err: any): string {
    // HttpErrorResponse carries the plain-text error of the server in err.error
    if (typeof err?.error === 'string' && err.error) {
      return err.error;
    }

    return err?.message || String(err);
  }
}
