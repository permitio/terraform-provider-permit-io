# Import an email template by its template type, in the environment the provider
# manages. The import reads the template as Permit holds it; the next apply updates
# it to match the configuration.
terraform import permitio_email_template.user_management user_management
