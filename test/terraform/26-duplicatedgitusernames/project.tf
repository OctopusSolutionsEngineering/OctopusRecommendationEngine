data "octopusdeploy_lifecycles" "lifecycle_default_lifecycle" {
  ids          = null
  partial_name = "Default Lifecycle"
  skip         = 0
  take         = 1
}

resource "octopusdeploy_project_group" "example" {
  description = "The development project group."
  name        = "Sample Project Group"
}

variable "testgitrepo" {
  type = string
}

variable "testgitusername" {
  type = string
}

variable "testgitpassword" {
  type = string
}

resource "octopusdeploy_project" "deploy_frontend_project" {
  default_guided_failure_mode          = "EnvironmentDefault"
  default_to_skip_if_already_installed = false
  description                          = "Test project"
  is_disabled                          = false
  is_discrete_channel_release          = false
  is_version_controlled                = false
  lifecycle_id                         = data.octopusdeploy_lifecycles.lifecycle_default_lifecycle.lifecycles[0].id
  name                                 = "Project A"
  project_group_id                     = octopusdeploy_project_group.example.id
  tenanted_deployment_participation    = "Untenanted"
  space_id                             = var.octopus_space_id
  included_library_variable_sets       = []

  connectivity_policy {
    allow_deployments_to_no_targets = false
    exclude_unhealthy_targets       = false
    skip_machine_behavior           = "SkipUnavailableMachines"
  }

  git_username_password_persistence_settings {
    password = var.testgitpassword
    url      = var.testgitrepo
    username = var.testgitusername
    base_path = ".octopus/projecta"
  }
}

resource "octopusdeploy_project" "deploy_frontend_project_2" {
  default_guided_failure_mode          = "EnvironmentDefault"
  default_to_skip_if_already_installed = false
  description                          = "Test project"
  is_disabled                          = false
  is_discrete_channel_release          = false
  is_version_controlled                = false
  lifecycle_id                         = data.octopusdeploy_lifecycles.lifecycle_default_lifecycle.lifecycles[0].id
  name                                 = "Project B"
  project_group_id                     = octopusdeploy_project_group.example.id
  tenanted_deployment_participation    = "Untenanted"
  space_id                             = var.octopus_space_id
  included_library_variable_sets       = []

  connectivity_policy {
    allow_deployments_to_no_targets = false
    exclude_unhealthy_targets       = false
    skip_machine_behavior           = "SkipUnavailableMachines"
  }

  git_username_password_persistence_settings {
    password = var.testgitpassword
    url      = var.testgitrepo
    username = var.testgitusername
    base_path = ".octopus/projectb"
  }
}