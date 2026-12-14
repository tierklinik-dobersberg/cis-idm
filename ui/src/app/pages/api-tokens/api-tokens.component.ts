import { CommonModule } from '@angular/common';
import { ChangeDetectionStrategy, ChangeDetectorRef, Component, OnInit, TrackByFunction, inject } from '@angular/core';
import { FormsModule, NgForm } from '@angular/forms';
import { RouterModule } from '@angular/router';
import { Timestamp } from '@bufbuild/protobuf';
import { ConnectError } from '@bufbuild/connect';
import { APIToken, Profile, Role } from '@tierklinik-dobersberg/apis';
import { L10nTranslateAsyncPipe } from 'angular-l10n';
import { Observable } from 'rxjs';
import { SELF_SERVICE } from 'src/app/clients';
import { TkdButtonDirective } from 'src/app/components/button';
import { ProfileService } from 'src/services/profile.service';

/** Number of days until a new token expires, 0 means no expiry. */
type ExpiryOption = 0 | 30 | 90 | 365;

@Component({
  selector: 'app-api-tokens',
  standalone: true,
  imports: [
    CommonModule,
    FormsModule,
    RouterModule,
    L10nTranslateAsyncPipe,
    TkdButtonDirective,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './api-tokens.component.html',
})
export class ApiTokensComponent implements OnInit {
  private readonly selfService = inject(SELF_SERVICE);
  private readonly cdr = inject(ChangeDetectorRef);

  readonly profile: Observable<Profile | null> = inject(ProfileService).profile;

  readonly expiryOptions: ExpiryOption[] = [30, 90, 365, 0];

  tokens: APIToken[] = [];
  loading = true;
  errMsg: string | null = null;

  // form state for new tokens
  description = '';
  expiryDays: ExpiryOption = 90;
  selectedRoles = new Set<string>();
  creating = false;

  /** The full token of a newly created token. It's only available once. */
  createdToken: string | null = null;
  copied = false;

  /** ID of the token for which the revoke confirmation is displayed. */
  confirmRevokeId: string | null = null;

  trackToken: TrackByFunction<APIToken> = (_, token) => token.id;
  trackRole: TrackByFunction<Role> = (_, role) => role.id;

  async ngOnInit() {
    await this.loadTokens();
  }

  async loadTokens() {
    try {
      const response = await this.selfService.listAPITokens({});
      this.tokens = response.tokens;
    } catch (err) {
      this.errMsg = ConnectError.from(err).rawMessage;
    }

    this.loading = false;
    this.cdr.markForCheck();
  }

  toggleRole(roleId: string, checked: boolean) {
    if (checked) {
      this.selectedRoles.add(roleId);
    } else {
      this.selectedRoles.delete(roleId);
    }
  }

  async createToken(form: NgForm) {
    const description = this.description.trim();
    if (!description || this.creating) {
      return;
    }

    this.creating = true;
    this.errMsg = null;
    this.createdToken = null;
    this.copied = false;

    let expires: Timestamp | undefined;
    if (this.expiryDays > 0) {
      expires = Timestamp.fromDate(new Date(Date.now() + this.expiryDays * 24 * 60 * 60 * 1000));
    }

    try {
      const response = await this.selfService.generateAPIToken({
        description,
        expires,
        // No roles means the token gets all roles of the user.
        roles: Array.from(this.selectedRoles),
      });

      // The response contains the full token (despite the field name).
      this.createdToken = response.token?.redactedToken || null;

      // reset the form (including its touched/dirty state) but keep the expiry selection.
      form.resetForm({ description: '', expiry: this.expiryDays });
      this.selectedRoles.clear();

      await this.loadTokens();
    } catch (err) {
      this.errMsg = ConnectError.from(err).rawMessage;
    }

    this.creating = false;
    this.cdr.markForCheck();
  }

  async copyCreatedToken() {
    if (!this.createdToken) {
      return;
    }

    try {
      await navigator.clipboard.writeText(this.createdToken);
      this.copied = true;
    } catch (err) {
      // e.g. not allowed in insecure contexts, the user can still copy manually.
      console.error(err);
    }

    this.cdr.markForCheck();
  }

  dismissCreatedToken() {
    this.createdToken = null;
    this.copied = false;
  }

  async revokeToken(id: string) {
    this.errMsg = null;

    try {
      await this.selfService.removeAPIToken({ id });
      this.confirmRevokeId = null;

      await this.loadTokens();
    } catch (err) {
      this.errMsg = ConnectError.from(err).rawMessage;
    }

    this.cdr.markForCheck();
  }

  isExpired(token: APIToken): boolean {
    return !!token.expires && token.expires.toDate().getTime() <= Date.now();
  }
}
